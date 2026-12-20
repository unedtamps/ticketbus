package config

import (
	"fmt"
	"strings"

	"github.com/caarlos0/env/v11"
)

// Config holds the DLQ admin service configuration.
type Config struct {
	AppEnv       string `env:"APP_ENV,required,notEmpty"`
	Port         string `env:"PORT,required,notEmpty"`
	DatabaseURL  string `env:"DATABASE_URL,required,notEmpty"`
	KafkaBrokers string `env:"KAFKA_BROKERS,required,notEmpty"`

	// DLQTopics is the comma-separated set of dead-letter topics this service
	// owns, for example payment.dlq,ticketing.dlq,mail.dlq.
	DLQTopics string `env:"DLQ_TOPICS,required,notEmpty"`

	// ConsumerGroupPrefix namespaces the ingest groups. Each topic gets its own
	// group (<prefix>-<topic>), so a rebalance on one topic never touches the
	// others and the readers do not race their joins.
	ConsumerGroupPrefix string `env:"CONSUMER_GROUP_PREFIX" envDefault:"dlq-admin"`

	// Ingest retries are effectively unbounded. A dead letter must not be lost
	// because Postgres was briefly unavailable, and there is no dead letter for
	// a dead letter.
	ConsumerMaxAttempts int `env:"CONSUMER_MAX_ATTEMPTS" envDefault:"1000000"`
	ConsumerRetryBaseMs int `env:"CONSUMER_RETRY_BASE_MS" envDefault:"200"`
	ConsumerRetryMaxMs  int `env:"CONSUMER_RETRY_MAX_MS" envDefault:"5000"`
}

// Load reads configuration from environment variables.
func Load() (*Config, error) {
	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return nil, fmt.Errorf("dlq config: %w", err)
	}
	return &cfg, nil
}

// Topics returns the configured dead-letter topics.
func (c *Config) Topics() []string {
	parts := strings.Split(c.DLQTopics, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Validate checks cross-field constraints.
func (c *Config) Validate() error {
	if len(c.Topics()) == 0 {
		return fmt.Errorf("DLQ_TOPICS must list at least one topic")
	}
	if c.ConsumerMaxAttempts < 1 {
		return fmt.Errorf("CONSUMER_MAX_ATTEMPTS must be > 0")
	}
	return nil
}
