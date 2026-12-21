// Package brand is the only place in the CLI where brand strings live (mirrors
// packages/config/src/brand.ts). Renaming the product means editing this file and the
// build defaults in internal/build.
package brand

const (
	// Name is the product name shown to users.
	Name = "vber.ai"
	// Binary is the command name.
	Binary = "vber"
	// KeyPrefix starts every API key.
	KeyPrefix = "sk-vb-"
	// SandboxKeyPrefix starts sandbox keys.
	SandboxKeyPrefix = "sk-vb-test-"
	// SignatureHeader carries the webhook signature.
	SignatureHeader = "X-Vber-Signature"
	// EnvPrefix prefixes every environment variable the CLI reads.
	EnvPrefix = "VBER_"
	// KeyringService names the OS keychain entry (one account per profile).
	KeyringService = "vber-cli"
	// ConfigDirName is the per-user configuration directory name.
	ConfigDirName = "vber"
	// AccentHex is the single brand accent (amber), equal to --brand-accent of packages/ui.
	AccentHex = "#f5a524"
)
