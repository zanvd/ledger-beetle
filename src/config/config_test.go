package config

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestDecode(t *testing.T) {
	t.Run("an empty file falls back to defaults", func(t *testing.T) {
		cfg, err := decode(strings.NewReader(""))
		if err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}

		want := defaults()
		if diff := cmp.Diff(&want, cfg); diff != "" {
			t.Errorf("config mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("a partial file merges with defaults", func(t *testing.T) {
		cfg, err := decode(strings.NewReader(`
logging:
  level: info
`))
		if err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}

		if cfg.Logging.Level != LogLevelInfo {
			t.Errorf("got logging.level %q, want %q", cfg.Logging.Level, LogLevelInfo)
		}
		if cfg.HTTP.Address != ":8080" {
			t.Errorf("got http.address %q, want default %q", cfg.HTTP.Address, ":8080")
		}
		if cfg.GRPC.Address != ":9090" {
			t.Errorf("got grpc.address %q, want default %q", cfg.GRPC.Address, ":9090")
		}
		if cfg.GRPC.MaxRecvMsgSize != 5*1024*1024 {
			t.Errorf("got grpc.max_recv_msg_size %d, want default %d", cfg.GRPC.MaxRecvMsgSize, 5*1024*1024)
		}
		if got := len(cfg.TigerBeetle.Addresses); got != 3 {
			t.Errorf("got %d default tigerbeetle addresses, want 3", got)
		}
	})

	t.Run("a fully specified file overrides every default", func(t *testing.T) {
		cfg, err := decode(strings.NewReader(`
tigerbeetle:
  cluster_id: 7
  addresses: ["10.0.0.1:3001"]
http:
  address: ":9090"
  shutdown_timeout: 10s
  read_header_timeout: 3s
  read_timeout: 8s
  write_timeout: 15s
  idle_timeout: 60s
grpc:
  address: ":9091"
  shutdown_timeout: 12s
  max_recv_msg_size: 1048576
logging:
  level: warn
  format: text
event:
  driver: kafka
  publish_shutdown_timeout: 15s
  kafka:
    brokers: ["broker-1:9092", "broker-2:9092"]
`))
		if err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}

		want := &Config{
			TigerBeetle: TigerBeetle{ClusterID: 7, Addresses: []string{"10.0.0.1:3001"}},
			HTTP: HTTP{
				Address:           ":9090",
				ShutdownTimeout:   Duration(10 * time.Second),
				ReadHeaderTimeout: Duration(3 * time.Second),
				ReadTimeout:       Duration(8 * time.Second),
				WriteTimeout:      Duration(15 * time.Second),
				IdleTimeout:       Duration(60 * time.Second),
			},
			GRPC: GRPC{
				Address:         ":9091",
				ShutdownTimeout: Duration(12 * time.Second),
				MaxRecvMsgSize:  1024 * 1024,
			},
			Logging: Logging{Level: LogLevelWarn, Format: LogFormatText},
			Event: Event{
				Driver:                 EventDriverKafka,
				PublishShutdownTimeout: Duration(15 * time.Second),
				Kafka:                  KafkaConfig{Brokers: []string{"broker-1:9092", "broker-2:9092"}},
			},
		}
		if diff := cmp.Diff(want, cfg); diff != "" {
			t.Errorf("config mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("every event driver constant decodes as itself", func(t *testing.T) {
		drivers := []struct {
			yaml string
			want EventDriver
		}{
			{"event:\n  driver: noop\n", EventDriverNoOp},
			{"event:\n  driver: kafka\n  kafka:\n    brokers: [\"broker:9092\"]\n", EventDriverKafka},
			{"event:\n  driver: rabbitmq\n  rabbitmq:\n    url: amqp://localhost\n", EventDriverRabbitMQ},
		}
		for _, d := range drivers {
			cfg, err := decode(strings.NewReader(d.yaml))
			if err != nil {
				t.Fatalf("got %v error decoding driver %q, want nil error", err, d.want)
			}
			if cfg.Event.Driver != d.want {
				t.Errorf("got event.driver %q, want %q", cfg.Event.Driver, d.want)
			}
		}
	})

	t.Run("every log level constant decodes as itself", func(t *testing.T) {
		levels := []LogLevel{LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError}
		for _, want := range levels {
			cfg, err := decode(strings.NewReader("logging:\n  level: " + string(want) + "\n"))
			if err != nil {
				t.Fatalf("got %v error decoding level %q, want nil error", err, want)
			}
			if cfg.Logging.Level != want {
				t.Errorf("got logging.level %q, want %q", cfg.Logging.Level, want)
			}
		}
	})

	t.Run("every log format constant decodes as itself", func(t *testing.T) {
		formats := []LogFormat{LogFormatJSON, LogFormatText}
		for _, want := range formats {
			cfg, err := decode(strings.NewReader("logging:\n  format: " + string(want) + "\n"))
			if err != nil {
				t.Fatalf("got %v error decoding format %q, want nil error", err, want)
			}
			if cfg.Logging.Format != want {
				t.Errorf("got logging.format %q, want %q", cfg.Logging.Format, want)
			}
		}
	})

	tests := []struct {
		name   string
		yaml   string
		errSub string
	}{
		{
			name:   "malformed YAML",
			yaml:   "logging: [this is not a mapping",
			errSub: "error parsing config file",
		},
		{
			name:   "invalid duration",
			yaml:   "http:\n  shutdown_timeout: \"not a duration\"\n",
			errSub: "invalid duration",
		},
		{
			name:   "unknown field",
			yaml:   "tigerbeetle:\n  adresses: [\"3001\"]\n",
			errSub: "adresses",
		},
		{
			name:   "invalid grpc duration",
			yaml:   "grpc:\n  shutdown_timeout: \"not a duration\"\n",
			errSub: "invalid duration",
		},
		{
			name:   "grpc address equal to the http address",
			yaml:   "grpc:\n  address: \":8080\"\n",
			errSub: "grpc.address",
		},
		{
			name:   "http address equal to the grpc address",
			yaml:   "http:\n  address: \":9090\"\n",
			errSub: "grpc.address",
		},
		{
			name:   "zero grpc max recv msg size",
			yaml:   "grpc:\n  max_recv_msg_size: 0\n",
			errSub: "grpc.max_recv_msg_size",
		},
		{
			name:   "negative grpc max recv msg size",
			yaml:   "grpc:\n  max_recv_msg_size: -1\n",
			errSub: "grpc.max_recv_msg_size",
		},
		{
			name:   "unknown logging level",
			yaml:   "logging:\n  level: verbose\n",
			errSub: "logging.level",
		},
		{
			name:   "unknown logging format",
			yaml:   "logging:\n  format: xml\n",
			errSub: "logging.format",
		},
		{
			name:   "empty tigerbeetle addresses",
			yaml:   "tigerbeetle:\n  addresses: []\n",
			errSub: "tigerbeetle.addresses",
		},
		{
			name:   "unknown event driver",
			yaml:   "event:\n  driver: sqs\n",
			errSub: "event.driver",
		},
		{
			name:   "kafka driver without brokers",
			yaml:   "event:\n  driver: kafka\n",
			errSub: "event.kafka.brokers",
		},
		{
			name:   "rabbitmq driver without url",
			yaml:   "event:\n  driver: rabbitmq\n",
			errSub: "event.rabbitmq.url",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decode(strings.NewReader(tt.yaml))
			if err == nil {
				t.Fatal("got nil error, want a validation error")
			}
			if !strings.Contains(err.Error(), tt.errSub) {
				t.Errorf("got error %q, want it to contain %q", err.Error(), tt.errSub)
			}
		})
	}
}

func TestLoad(t *testing.T) {
	t.Run("a missing file returns an error", func(t *testing.T) {
		_, err := Load("does-not-exist.yaml")
		if err == nil {
			t.Fatal("got nil error, want an error")
		}
		if !strings.Contains(err.Error(), "error opening config file") {
			t.Errorf("got error %q, want it to contain %q", err.Error(), "error opening config file")
		}
	})
}
