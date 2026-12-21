package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/config"
)

// The upload cache makes a command that names local files send the same request body every time
// it runs: a file already uploaded (same API, same key, same bytes) is referenced by the URL it got
// then instead of being uploaded again under a new id. A rerun under the same --idempotency-key
// therefore replays the first result instead of failing idempotency_key_reused, and
// `quote` followed by `run` uploads once. Entries hold no file names, paths or keys: each is
// addressed by a digest of the client scope (api.Client.Scope) and the file's size, SHA-256 and
// content type, and the file is checked with GET /v1/files/{id} before it is reused.

const (
	uploadCacheFile = "uploads.json"
	// uploadReuseMinLife is the life a cached upload must have left to be referenced again: the
	// server's own floor for reusing a stored input (storage reuseMinLife), since a task re-signs
	// its inputs when it is submitted.
	uploadReuseMinLife = 5 * time.Minute
	// uploadCacheMax bounds the file; files live a day, so this is never reached
	// in ordinary use.
	uploadCacheMax = 512
)

type uploadEntry struct {
	FileID    string `json:"file_id"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expires_at"`
}

type uploadCacheDoc struct {
	Version int                    `json:"version"`
	Files   map[string]uploadEntry `json:"files"`
}

func uploadCacheKey(scope string, lf *api.LocalFile) string {
	sum := sha256.Sum256([]byte("v1\x00" + scope + "\x00" + lf.SHA256 + "\x00" + strconv.FormatInt(lf.Size, 10) + "\x00" + lf.ContentType))
	return hex.EncodeToString(sum[:])
}

func (a *App) uploadCachePath() string {
	if a.cfgDir == "" {
		return ""
	}
	return filepath.Join(a.cfgDir, uploadCacheFile)
}

// loadUploadCache reads the cache; a missing, unreadable or foreign file is an empty cache.
func (a *App) loadUploadCache() map[string]uploadEntry {
	out := map[string]uploadEntry{}
	path := a.uploadCachePath()
	if path == "" {
		return out
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var doc uploadCacheDoc
	if json.Unmarshal(b, &doc) != nil || doc.Version != 1 {
		return out
	}
	for k, e := range doc.Files {
		if e.FileID != "" && e.URL != "" {
			out[k] = e
		}
	}
	return out
}

// updateUploadCache re-reads the cache (another command may have written it meanwhile), applies
// the change, drops expired entries and writes it back owner-only. Best effort: a cache that
// cannot be written only costs the next run an upload.
func (a *App) updateUploadCache(key string, e *uploadEntry) {
	path := a.uploadCachePath()
	if path == "" {
		return
	}
	files := a.loadUploadCache()
	if e == nil {
		delete(files, key)
	} else {
		files[key] = *e
	}
	now := a.now().Unix()
	for k, x := range files {
		if x.ExpiresAt <= now {
			delete(files, k)
		}
	}
	if len(files) > uploadCacheMax {
		keys := make([]string, 0, len(files))
		for k := range files {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return files[keys[i]].ExpiresAt < files[keys[j]].ExpiresAt })
		for _, k := range keys[:len(files)-uploadCacheMax] {
			delete(files, k)
		}
	}
	b, err := json.Marshal(uploadCacheDoc{Version: 1, Files: files})
	if err != nil {
		return
	}
	if err := os.MkdirAll(a.cfgDir, 0o700); err != nil {
		return
	}
	_ = config.WriteFileAtomic(path, append(b, '\n'), 0o600)
}

// cachedUpload returns the URL of an earlier upload of the same bytes when the API still has it
// ready with enough life left. A file the API no longer knows (deleted, expired, another account)
// is forgotten; any other failure is returned, because uploading again would change the request
// and lose the idempotent replay this cache exists for.
func (a *App) cachedUpload(ctx context.Context, client *api.Client, key string, lf *api.LocalFile) (*api.File, bool, error) {
	e, ok := a.loadUploadCache()[key]
	floor := a.now().Add(uploadReuseMinLife).Unix()
	if !ok {
		return nil, false, nil
	}
	if e.ExpiresAt < floor {
		a.updateUploadCache(key, nil)
		return nil, false, nil
	}
	f, err := client.GetFile(ctx, e.FileID)
	if err != nil {
		var ae *api.Error
		if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			a.updateUploadCache(key, nil)
			return nil, false, nil
		}
		return nil, false, err
	}
	if f.Status != "ready" || f.URL == nil || *f.URL == "" || f.Size != lf.Size || (f.ExpiresAt != nil && *f.ExpiresAt < floor) {
		a.updateUploadCache(key, nil)
		return nil, false, nil
	}
	return f, true, nil
}
