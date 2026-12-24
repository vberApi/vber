package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Progress receives transfer progress; total is -1 when unknown.
type Progress func(done, total int64)

// TransferClient is the HTTP client for pre-signed upload URLs and result downloads. It never
// carries the API key: those URLs are authorised by their signature (or are public CDN links).
func TransferClient() *http.Client {
	hc := DefaultHTTPClient()
	hc.Transport.(*http.Transport).ResponseHeaderTimeout = 90 * time.Second //nolint:forcetypeassert // set by DefaultHTTPClient
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" && via[len(via)-1].URL.Scheme == "https" {
			return errors.New("refusing a redirect from https to http")
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return hc
}

// UploadResult is a file that is ready to be referenced by URL inputs.
type UploadResult struct {
	File *File
	URL  string
	// Existing: the asset library already held these bytes, so that file is returned and nothing
	// was sent.
	Existing bool
}

// LibraryOptions place an upload in the asset library.
type LibraryOptions struct {
	Folder string
	Tags   []string
}

// ErrFileRejected means the platform refused the uploaded content.
var ErrFileRejected = errors.New("the file was rejected")

// LocalFile is a local file inspected for upload: what POST /v1/files declares about it.
type LocalFile struct {
	Path        string
	Size        int64
	SHA256      string // hex
	ContentType string
}

// InspectFile hashes a regular, non-empty local file and detects its content type.
func InspectFile(path string) (*LocalFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if st.Size() == 0 {
		return nil, fmt.Errorf("%s is empty", path)
	}
	h := sha256.New()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	h.Write(head[:n])
	size, err := io.Copy(h, f)
	if err != nil {
		return nil, err
	}
	return &LocalFile{Path: path, Size: int64(n) + size, SHA256: hex.EncodeToString(h.Sum(nil)), ContentType: DetectContentType(path, head[:n])}, nil
}

// UploadFile registers a local file, PUTs its bytes to the pre-signed URL and waits until the
// platform marks it ready. The content is hashed first so the platform can verify it.
func (c *Client) UploadFile(ctx context.Context, transfer *http.Client, path string, progress Progress) (*UploadResult, error) {
	lf, err := InspectFile(path)
	if err != nil {
		return nil, err
	}
	return c.Upload(ctx, transfer, lf, progress)
}

// Upload uploads an inspected file as a one-off input. The platform verifies the bytes against
// lf.SHA256, so a file changed since InspectFile is rejected rather than stored under the wrong hash.
func (c *Client) Upload(ctx context.Context, transfer *http.Client, lf *LocalFile, progress Progress) (*UploadResult, error) {
	return c.upload(ctx, transfer, lf, FileCreate{}, progress)
}

// UploadToLibrary uploads an inspected file to the asset library, where it is kept until it is
// deleted. The library is deduplicated by SHA-256: when it already holds these bytes the API
// answers with that file and no upload instructions, and nothing is sent (Existing).
func (c *Client) UploadToLibrary(ctx context.Context, transfer *http.Client, lf *LocalFile, o LibraryOptions, progress Progress) (*UploadResult, error) {
	return c.upload(ctx, transfer, lf, FileCreate{Purpose: "library", Folder: o.Folder, Tags: o.Tags}, progress)
}

func (c *Client) upload(ctx context.Context, transfer *http.Client, lf *LocalFile, fc FileCreate, progress Progress) (*UploadResult, error) {
	f, err := os.Open(lf.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fc.Filename, fc.ContentType, fc.Size, fc.SHA256 = SafeFilename(filepath.Base(lf.Path)), lf.ContentType, lf.Size, lf.SHA256
	created, err := c.CreateFile(ctx, fc)
	if err != nil {
		return nil, err
	}
	if created.Upload == nil {
		if fc.Purpose != "library" {
			return nil, errors.New("the API returned no upload instructions")
		}
		if created.Status == "ready" && created.URL != nil && *created.URL != "" {
			return &UploadResult{File: created, URL: *created.URL, Existing: true}, nil
		}
		res, err := c.waitFileReady(ctx, created.ID)
		if err != nil {
			return nil, err
		}
		res.Existing = true
		return res, nil
	}
	if err := putUpload(ctx, transfer, created.Upload, io.LimitReader(f, lf.Size), lf.Size, progress); err != nil {
		return nil, err
	}
	return c.waitFileReady(ctx, created.ID)
}

func putUpload(ctx context.Context, transfer *http.Client, up *Upload, body io.Reader, size int64, progress Progress) error {
	u, err := url.Parse(up.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("the API returned an invalid upload URL")
	}
	method := up.Method
	if method == "" {
		method = http.MethodPut
	}
	req, err := http.NewRequestWithContext(ctx, method, up.URL, &countingReader{r: body, total: size, progress: progress})
	if err != nil {
		return err
	}
	req.ContentLength = size
	for k, v := range up.Headers {
		req.Header.Set(k, v)
	}
	resp, err := transfer.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &NetworkError{Err: err, Host: u.Host}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("upload failed: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) waitFileReady(ctx context.Context, id string) (*UploadResult, error) {
	deadline := time.Now().Add(3 * time.Minute)
	delay := 300 * time.Millisecond
	for {
		f, err := c.GetFile(ctx, id)
		if err != nil {
			return nil, err
		}
		switch f.Status {
		case "ready":
			if f.URL == nil || *f.URL == "" {
				return nil, errors.New("the file is ready but has no URL")
			}
			return &UploadResult{File: f, URL: *f.URL}, nil
		case "rejected":
			return nil, fmt.Errorf("%w: %s", ErrFileRejected, f.Filename)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the file %s was not ready after 3 minutes", id)
		}
		if err := c.sleep(ctx, delay); err != nil {
			return nil, err
		}
		if delay < 2*time.Second {
			delay *= 2
		}
	}
}

// mediaTypes are the MIME types the API knows files by, by extension. The system's own table comes
// after it: it lacks most 3D formats and gives some of them (.obj, .stl) another type.
var mediaTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif", ".avif": "image/avif", ".svg": "image/svg+xml",
	".mp4": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".flac": "audio/flac", ".aac": "audio/aac",
	".glb": "model/gltf-binary", ".gltf": "model/gltf+json", ".fbx": "model/fbx", ".obj": "model/obj", ".mtl": "model/mtl", ".stl": "model/stl",
	".usdz": "model/vnd.usdz+zip", ".3mf": "model/3mf", ".ply": "model/ply", ".splat": "model/splat", ".blend": "application/x-blender",
	".zip": "application/zip", ".json": "application/json", ".pdf": "application/pdf", ".txt": "text/plain", ".md": "text/markdown", ".csv": "text/csv",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

// ExtensionByType is the extension, with its dot, of a media type; "" for one that names no format.
func ExtensionByType(mediaType string) string {
	if mediaType == "audio/x-wav" || mediaType == "audio/wave" {
		return ".wav"
	}
	for ext, t := range mediaTypes {
		if t == mediaType {
			return ext
		}
	}
	return ""
}

// DetectContentType picks the MIME type from the extension, then from the content.
func DetectContentType(path string, head []byte) string {
	if t := mediaTypes[strings.ToLower(filepath.Ext(path))]; t != "" {
		return t
	}
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); t != "" {
		if mt, _, err := mime.ParseMediaType(t); err == nil {
			return mt
		}
	}
	t := http.DetectContentType(head)
	if mt, _, err := mime.ParseMediaType(t); err == nil {
		return mt
	}
	return "application/octet-stream"
}

// SafeFilename keeps a name printable and free of path separators.
func SafeFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == ':' || r < 0x20 || r == 0x7f:
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.Trim(b.String(), ". ")
	if s == "" {
		return "file"
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

type countingReader struct {
	r        io.Reader
	done     int64
	total    int64
	progress Progress
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.done += int64(n)
	if c.progress != nil && n > 0 {
		c.progress(c.done, c.total)
	}
	return n, err
}

// ---- downloads ----------------------------------------------------------------------------------

// DownloadResult describes a finished download.
type DownloadResult struct {
	Path        string
	Bytes       int64
	Resumed     bool
	Skipped     bool
	ContentType string
}

type partMeta struct {
	Validator string `json:"validator"` // ETag or Last-Modified of the partial content
	Total     int64  `json:"total"`
}

// ErrGone means the link does not work (any more): 403, 404 or 410. The partial file stays, for a new
// link to the same file; DiscardPartial removes it when there is none.
var ErrGone = errors.New("the result is no longer available")

// DiscardPartial removes what an interrupted Download to dest left behind.
func DiscardPartial(dest string) {
	_ = os.Remove(dest + ".part")
	_ = os.Remove(dest + ".part.json")
}

// Download fetches rawURL into dest. An interrupted download leaves dest+".part" (and a small
// ".part.json" validator) behind; the next call resumes it with a Range request guarded by If-Range,
// so a changed object restarts from zero instead of being spliced.
func Download(ctx context.Context, hc *http.Client, rawURL, dest string, overwrite bool, progress Progress) (*DownloadResult, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("refusing to download %q: not an http(s) URL", rawURL)
	}
	if !overwrite {
		if st, err := os.Stat(dest); err == nil && st.Mode().IsRegular() {
			return &DownloadResult{Path: dest, Bytes: st.Size(), Skipped: true}, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return nil, err
	}
	part, metaPath := dest+".part", dest+".part.json"
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		res, err := downloadOnce(ctx, hc, u, part, metaPath, progress)
		if err == nil {
			if err := os.Rename(part, dest); err != nil {
				return nil, err
			}
			_ = os.Remove(metaPath)
			res.Path = dest
			return res, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var perm *permanentError
		if errors.As(err, &perm) {
			return nil, perm.err
		}
		lastErr = err
		t := time.NewTimer(time.Duration(attempt+1) * 700 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
	// The partial file stays: the caller says which command resumes it (a rerun of `run` would
	// start, and pay for, a new request).
	return nil, fmt.Errorf("download failed after retries: %w", lastErr)
}

type permanentError struct{ err error }

func (p *permanentError) Error() string { return p.err.Error() }

func downloadOnce(ctx context.Context, hc *http.Client, u *url.URL, part, metaPath string, progress Progress) (*DownloadResult, error) {
	var offset int64
	var meta partMeta
	if st, err := os.Stat(part); err == nil {
		if b, err := os.ReadFile(metaPath); err == nil && json.Unmarshal(b, &meta) == nil && meta.Validator != "" {
			offset = st.Size()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
		req.Header.Set("If-Range", meta.Validator)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, &NetworkError{Err: err, Host: u.Host}
	}
	defer func() { _ = resp.Body.Close() }()

	flags := os.O_CREATE | os.O_WRONLY
	resumed := false
	total := resp.ContentLength
	switch {
	case resp.StatusCode == http.StatusPartialContent && offset > 0:
		flags |= os.O_APPEND
		resumed = true
		if total >= 0 {
			total += offset
		}
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 && meta.Total == offset:
		return &DownloadResult{Bytes: offset, Resumed: true}, nil // already complete
	case resp.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC
		offset = 0
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone:
		return nil, &permanentError{fmt.Errorf("%w (HTTP %d); results expire after their retention period", ErrGone, resp.StatusCode)}
	default:
		return nil, fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	validator := resp.Header.Get("ETag")
	if validator == "" || strings.HasPrefix(validator, "W/") {
		validator = resp.Header.Get("Last-Modified")
	}
	if validator != "" {
		b, _ := json.Marshal(partMeta{Validator: validator, Total: total})
		_ = os.WriteFile(metaPath, b, 0o600)
	} else {
		_ = os.Remove(metaPath)
	}
	out, err := os.OpenFile(part, flags, 0o644) //nolint:gosec // G302: results are ordinary user files, like curl -o
	if err != nil {
		return nil, &permanentError{err}
	}
	cr := &countingReader{r: resp.Body, done: offset, total: total, progress: progress}
	if progress != nil {
		progress(offset, total)
	}
	_, copyErr := io.Copy(out, cr)
	closeErr := out.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if closeErr != nil {
		return nil, &permanentError{closeErr}
	}
	if total >= 0 && cr.done != total {
		return nil, fmt.Errorf("download incomplete: %d of %d bytes", cr.done, total)
	}
	return &DownloadResult{Bytes: cr.done, Resumed: resumed, ContentType: resp.Header.Get("Content-Type")}, nil
}
