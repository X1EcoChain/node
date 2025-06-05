package minivalidatorconfig

// Config is the configuration parameters of mini validator.
type Config struct {
	Enabled                bool   // Whether to enable mini validator
	SkippedBlocksScanDepth uint64 // The depth of skipped blocks to scan from the head on the minivalidator boot
}

// DefaultConfig contains default settings for mini validator.
var DefaultConfig = Config{
	Enabled:                false,
	SkippedBlocksScanDepth: 100,
}
