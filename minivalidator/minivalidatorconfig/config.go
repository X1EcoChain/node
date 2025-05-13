package minivalidatorconfig

import "time"

// Config is the configuration parameters of mini validator.
type Config struct {
	Enabled  bool          // Whether to enable mini validator
	Recommit time.Duration // The time interval for mini validator to re-create validating work
}

// DefaultConfig contains default settings for mini validator.
var DefaultConfig = Config{
	Enabled:  false,
	Recommit: 3 * time.Second,
}
