package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	TigerBeetle TigerBeetle `yaml:"tigerbeetle"`
	HTTP        HTTP        `yaml:"http"`
	GRPC        GRPC        `yaml:"grpc"`
	Logging     Logging     `yaml:"logging"`
	Event       Event       `yaml:"event"`
}

type TigerBeetle struct {
	ClusterID uint64   `yaml:"cluster_id"`
	Addresses []string `yaml:"addresses"`
}

type HTTP struct {
	Address           string   `yaml:"address"`
	ShutdownTimeout   Duration `yaml:"shutdown_timeout"`
	ReadHeaderTimeout Duration `yaml:"read_header_timeout"`
	ReadTimeout       Duration `yaml:"read_timeout"`
	WriteTimeout      Duration `yaml:"write_timeout"`
	IdleTimeout       Duration `yaml:"idle_timeout"`
}

type GRPC struct {
	Address         string   `yaml:"address"`
	ShutdownTimeout Duration `yaml:"shutdown_timeout"`
	MaxRecvMsgSize  int      `yaml:"max_recv_msg_size"`
}

type Logging struct {
	Level  LogLevel  `yaml:"level"`
	Format LogFormat `yaml:"format"`
}

type LogLevel string

const (
	LogLevelDebug LogLevel = "debug"
	LogLevelInfo  LogLevel = "info"
	LogLevelWarn  LogLevel = "warn"
	LogLevelError LogLevel = "error"
)

type LogFormat string

const (
	LogFormatJSON LogFormat = "json"
	LogFormatText LogFormat = "text"
)

type Event struct {
	Driver                 EventDriver    `yaml:"driver"`
	PublishShutdownTimeout Duration       `yaml:"publish_shutdown_timeout"`
	Kafka                  KafkaConfig    `yaml:"kafka"`
	RabbitMQ               RabbitMQConfig `yaml:"rabbitmq"`
}

type EventDriver string

const (
	EventDriverNoOp     EventDriver = "noop"
	EventDriverKafka    EventDriver = "kafka"
	EventDriverRabbitMQ EventDriver = "rabbitmq"
)

type KafkaConfig struct {
	Brokers []string `yaml:"brokers"`
}

type RabbitMQConfig struct {
	URL string `yaml:"url"`
}

func defaults() Config {
	return Config{
		TigerBeetle: TigerBeetle{
			ClusterID: 0,
			Addresses: []string{"3001", "3002", "3003"},
		},
		HTTP: HTTP{
			Address:           ":8080",
			ShutdownTimeout:   Duration(5 * time.Second),
			ReadHeaderTimeout: Duration(5 * time.Second),
			ReadTimeout:       Duration(10 * time.Second),
			WriteTimeout:      Duration(20 * time.Second),
			IdleTimeout:       Duration(90 * time.Second),
		},
		GRPC: GRPC{
			Address:         ":9090",
			ShutdownTimeout: Duration(5 * time.Second),
			MaxRecvMsgSize:  5 * 1024 * 1024, // 5 MiB
		},
		Logging: Logging{
			Level:  LogLevelDebug,
			Format: LogFormatJSON,
		},
		Event: Event{
			Driver:                 "noop",
			PublishShutdownTimeout: Duration(5 * time.Second),
		},
	}
}

func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("error opening config file: %w", err)
	}
	defer f.Close()

	return decode(f)
}

func decode(r io.Reader) (*Config, error) {
	cfg := defaults()

	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("error parsing config file: %w", err)
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return &cfg, nil
}

func (c Config) validate() error {
	switch c.Logging.Level {
	case LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
	default:
		return fmt.Errorf("logging.level: unknown level %q", c.Logging.Level)
	}

	switch c.Logging.Format {
	case LogFormatJSON, LogFormatText:
	default:
		return fmt.Errorf("logging.format: unknown format %q", c.Logging.Format)
	}

	if len(c.TigerBeetle.Addresses) == 0 {
		return errors.New("tigerbeetle.addresses: at least one address is required")
	}

	if c.GRPC.Address == c.HTTP.Address {
		return fmt.Errorf("grpc.address: must differ from http.address, both are %q", c.GRPC.Address)
	}

	if c.GRPC.MaxRecvMsgSize <= 0 {
		return fmt.Errorf("grpc.max_recv_msg_size: must be positive, got %d", c.GRPC.MaxRecvMsgSize)
	}

	switch c.Event.Driver {
	case EventDriverNoOp:
	case EventDriverKafka:
		if len(c.Event.Kafka.Brokers) == 0 {
			return errors.New(`event.kafka.brokers: at least one broker is required when event.driver is "kafka"`)
		}
	case EventDriverRabbitMQ:
		if c.Event.RabbitMQ.URL == "" {
			return errors.New(`event.rabbitmq.url: required when event.driver is "rabbitmq"`)
		}
	default:
		return fmt.Errorf("event.driver: unknown driver %q", c.Event.Driver)
	}

	return nil
}

// Duration wraps time.Duration so it can be unmarshaled from YAML strings
// like "5s", since time.Duration has no built-in YAML decoding.
type Duration time.Duration

func (d *Duration) Duration() time.Duration {
	return time.Duration(*d)
}

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}

	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}

	*d = Duration(parsed)
	return nil
}
