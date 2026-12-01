package config

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const MasterKeySize = 32

// Config holds static infrastructure configuration loaded once at startup.
type Config struct {
	Server    ServerConfig    `yaml:"server"`
	Relay     RelayConfig     `yaml:"relay"`
	Postgres  PostgresConfig  `yaml:"postgres"`
	Redis     RedisConfig     `yaml:"redis"`
	Admission AdmissionConfig `yaml:"admission"`
	Ledger    LedgerConfig    `yaml:"ledger"`
	Security  SecurityConfig  `yaml:"security"`
}

// ServerConfig controls net/http + Gin listener timeouts and graceful drain timing.
type ServerConfig struct {
	ListenAddr        string        `yaml:"listen_addr"`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
	DrainWait         time.Duration `yaml:"drain_wait"`
	ShutdownTimeout   time.Duration `yaml:"shutdown_timeout"`
	NonStreamTimeout  time.Duration `yaml:"non_stream_timeout"`
}

// RelayConfig controls upstream dial/stream deadlines, SSE heartbeats, body bounds, and snapshot refresh cadence.
type RelayConfig struct {
	DialTimeout             time.Duration `yaml:"dial_timeout"`
	FirstByteTimeout        time.Duration `yaml:"first_byte_timeout"`
	UpstreamIdleTimeout     time.Duration `yaml:"upstream_idle_timeout"`
	HeartbeatInterval       time.Duration `yaml:"heartbeat_interval"`
	MaxRequestBodyBytes     int64         `yaml:"max_request_body_bytes"`
	SnapshotRefreshInterval time.Duration `yaml:"snapshot_refresh_interval"`
}

// PostgresConfig configures the authoritative control-plane and ledger database pool.
type PostgresConfig struct {
	DSN      string `yaml:"dsn"`
	MaxConns int32  `yaml:"max_conns"`
	MinConns int32  `yaml:"min_conns"`
}

// RedisConfig configures the Redis 7 admission and config-invalidation instance.
type RedisConfig struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

// AdmissionConfig controls token reservation defaults, Redis timeouts, and local 1/N fallback behavior.
type AdmissionConfig struct {
	ClusterNodes           int           `yaml:"cluster_nodes"`
	DefaultMaxOutputTokens int32         `yaml:"default_max_output_tokens"`
	LeaseTTL               time.Duration `yaml:"lease_ttl"`
	RedisTimeout           time.Duration `yaml:"redis_timeout"`
	FallbackCooldown       time.Duration `yaml:"fallback_cooldown"`
}

// LedgerConfig controls the bounded async ledger channel and batch database flushing.
type LedgerConfig struct {
	QueueSize     int           `yaml:"queue_size"`
	BatchSize     int           `yaml:"batch_size"`
	FlushInterval time.Duration `yaml:"flush_interval"`
}

// SecurityConfig holds symmetric master key material, JWT signing settings, and bootstrap admin credentials.
type SecurityConfig struct {
	MasterKey      string        `yaml:"master_key"`
	MasterKeyBytes [32]byte      `yaml:"-"`
	JWTSecret      string        `yaml:"jwt_secret"`
	JWTTTL         time.Duration `yaml:"jwt_ttl"`
	AdminUsername  string        `yaml:"admin_username"`
	AdminPassword  string        `yaml:"admin_password"`
}

// Default returns a Config populated with safe baseline infrastructure defaults.
func Default() Config {
	return Config{
		Server: ServerConfig{
			ListenAddr:        ":8080",
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
			DrainWait:         3 * time.Second,
			ShutdownTimeout:   15 * time.Second,
			NonStreamTimeout:  30 * time.Second,
		},
		Relay: RelayConfig{
			DialTimeout:             5 * time.Second,
			FirstByteTimeout:        30 * time.Second,
			UpstreamIdleTimeout:     60 * time.Second,
			HeartbeatInterval:       15 * time.Second,
			MaxRequestBodyBytes:     4 << 20, // 4 MiB
			SnapshotRefreshInterval: 10 * time.Second,
		},
		Postgres: PostgresConfig{
			MaxConns: 20,
			MinConns: 2,
		},
		Redis: RedisConfig{
			Addr: "127.0.0.1:6379",
			DB:   0,
		},
		Admission: AdmissionConfig{
			ClusterNodes:           1,
			DefaultMaxOutputTokens: 4096,
			LeaseTTL:               180 * time.Second,
			RedisTimeout:           150 * time.Millisecond,
			FallbackCooldown:       3 * time.Second,
		},
		Ledger: LedgerConfig{
			QueueSize:     4096,
			BatchSize:     128,
			FlushInterval: 500 * time.Millisecond,
		},
		Security: SecurityConfig{
			JWTTTL:        24 * time.Hour,
			AdminUsername: "admin",
		},
	}
}

// Load reads YAML from path (when non-empty), overlays GATEWAY_* environment variables,
// and validates all required fields in fail-fast mode.
func Load(path string) (Config, error) {
	var data []byte
	if strings.TrimSpace(path) != "" {
		var err error
		data, err = os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("read config file %q: %w", path, err)
		}
	}
	return LoadFromBytes(data, os.Getenv)
}

// LoadFromBytes parses optional YAML bytes, overlays GATEWAY_* values via getenv, and validates.
func LoadFromBytes(data []byte, getenv func(string) string) (Config, error) {
	cfg := Default()
	if len(data) > 0 {
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return Config{}, fmt.Errorf("parse yaml config: %w", err)
		}
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if err := cfg.applyEnv(getenv); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) applyEnv(getenv func(string) string) error {
	setStr := func(key string, dst *string) {
		if v := getenv(key); v != "" {
			*dst = v
		}
	}
	setDur := func(key string, dst *time.Duration) error {
		v := strings.TrimSpace(getenv(key))
		if v == "" {
			return nil
		}
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("invalid duration for %s: %w", key, err)
		}
		*dst = d
		return nil
	}
	setInt := func(key string, dst *int) error {
		v := strings.TrimSpace(getenv(key))
		if v == "" {
			return nil
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid integer for %s: %w", key, err)
		}
		*dst = n
		return nil
	}
	setInt32 := func(key string, dst *int32) error {
		v := strings.TrimSpace(getenv(key))
		if v == "" {
			return nil
		}
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			return fmt.Errorf("invalid int32 for %s: %w", key, err)
		}
		*dst = int32(n)
		return nil
	}
	setInt64 := func(key string, dst *int64) error {
		v := strings.TrimSpace(getenv(key))
		if v == "" {
			return nil
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid int64 for %s: %w", key, err)
		}
		*dst = n
		return nil
	}

	setStr("GATEWAY_SERVER_LISTEN_ADDR", &c.Server.ListenAddr)
	setStr("GATEWAY_POSTGRES_DSN", &c.Postgres.DSN)
	setStr("GATEWAY_REDIS_ADDR", &c.Redis.Addr)
	setStr("GATEWAY_REDIS_PASSWORD", &c.Redis.Password)
	setStr("GATEWAY_MASTER_KEY", &c.Security.MasterKey)
	setStr("GATEWAY_JWT_SECRET", &c.Security.JWTSecret)
	setStr("GATEWAY_ADMIN_USERNAME", &c.Security.AdminUsername)
	setStr("GATEWAY_ADMIN_PASSWORD", &c.Security.AdminPassword)

	durFields := []struct {
		key string
		dst *time.Duration
	}{
		{"GATEWAY_SERVER_READ_HEADER_TIMEOUT", &c.Server.ReadHeaderTimeout},
		{"GATEWAY_SERVER_IDLE_TIMEOUT", &c.Server.IdleTimeout},
		{"GATEWAY_SERVER_DRAIN_WAIT", &c.Server.DrainWait},
		{"GATEWAY_SERVER_SHUTDOWN_TIMEOUT", &c.Server.ShutdownTimeout},
		{"GATEWAY_SERVER_NON_STREAM_TIMEOUT", &c.Server.NonStreamTimeout},
		{"GATEWAY_RELAY_DIAL_TIMEOUT", &c.Relay.DialTimeout},
		{"GATEWAY_RELAY_FIRST_BYTE_TIMEOUT", &c.Relay.FirstByteTimeout},
		{"GATEWAY_RELAY_UPSTREAM_IDLE_TIMEOUT", &c.Relay.UpstreamIdleTimeout},
		{"GATEWAY_RELAY_HEARTBEAT_INTERVAL", &c.Relay.HeartbeatInterval},
		{"GATEWAY_RELAY_SNAPSHOT_REFRESH_INTERVAL", &c.Relay.SnapshotRefreshInterval},
		{"GATEWAY_ADMISSION_LEASE_TTL", &c.Admission.LeaseTTL},
		{"GATEWAY_ADMISSION_REDIS_TIMEOUT", &c.Admission.RedisTimeout},
		{"GATEWAY_ADMISSION_FALLBACK_COOLDOWN", &c.Admission.FallbackCooldown},
		{"GATEWAY_LEDGER_FLUSH_INTERVAL", &c.Ledger.FlushInterval},
		{"GATEWAY_JWT_TTL", &c.Security.JWTTTL},
	}
	for _, f := range durFields {
		if err := setDur(f.key, f.dst); err != nil {
			return err
		}
	}

	if err := setInt64("GATEWAY_RELAY_MAX_REQUEST_BODY_BYTES", &c.Relay.MaxRequestBodyBytes); err != nil {
		return err
	}

	if err := setInt32("GATEWAY_POSTGRES_MAX_CONNS", &c.Postgres.MaxConns); err != nil {
		return err
	}
	if err := setInt32("GATEWAY_POSTGRES_MIN_CONNS", &c.Postgres.MinConns); err != nil {
		return err
	}
	if err := setInt("GATEWAY_REDIS_DB", &c.Redis.DB); err != nil {
		return err
	}
	if err := setInt("GATEWAY_ADMISSION_CLUSTER_NODES", &c.Admission.ClusterNodes); err != nil {
		return err
	}
	if err := setInt32("GATEWAY_ADMISSION_DEFAULT_MAX_OUTPUT_TOKENS", &c.Admission.DefaultMaxOutputTokens); err != nil {
		return err
	}
	if err := setInt("GATEWAY_LEDGER_QUEUE_SIZE", &c.Ledger.QueueSize); err != nil {
		return err
	}
	if err := setInt("GATEWAY_LEDGER_BATCH_SIZE", &c.Ledger.BatchSize); err != nil {
		return err
	}
	return nil
}

// Validate checks configuration invariants and decodes Security.MasterKey into MasterKeyBytes.
func (c *Config) Validate() error {
	var errs []error

	if strings.TrimSpace(c.Server.ListenAddr) == "" {
		errs = append(errs, errors.New("server.listen_addr is required"))
	}
	if c.Server.ReadHeaderTimeout <= 0 {
		errs = append(errs, errors.New("server.read_header_timeout must be positive"))
	}
	if c.Server.IdleTimeout <= 0 {
		errs = append(errs, errors.New("server.idle_timeout must be positive"))
	}
	if c.Server.DrainWait < 0 {
		errs = append(errs, errors.New("server.drain_wait must be non-negative"))
	}
	if c.Server.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("server.shutdown_timeout must be positive"))
	}
	if c.Server.NonStreamTimeout <= 0 {
		errs = append(errs, errors.New("server.non_stream_timeout must be positive"))
	}
	if c.Relay.DialTimeout <= 0 {
		errs = append(errs, errors.New("relay.dial_timeout must be positive"))
	}
	if c.Relay.FirstByteTimeout <= 0 {
		errs = append(errs, errors.New("relay.first_byte_timeout must be positive"))
	}
	if c.Relay.UpstreamIdleTimeout <= 0 {
		errs = append(errs, errors.New("relay.upstream_idle_timeout must be positive"))
	}
	if c.Relay.HeartbeatInterval <= 0 {
		errs = append(errs, errors.New("relay.heartbeat_interval must be positive"))
	}
	if c.Relay.MaxRequestBodyBytes <= 0 {
		errs = append(errs, errors.New("relay.max_request_body_bytes must be positive"))
	}
	if c.Relay.SnapshotRefreshInterval <= 0 {
		errs = append(errs, errors.New("relay.snapshot_refresh_interval must be positive"))
	}

	if strings.TrimSpace(c.Postgres.DSN) == "" {
		errs = append(errs, errors.New("postgres.dsn is required"))
	}
	if c.Postgres.MinConns < 0 {
		errs = append(errs, errors.New("postgres.min_conns must be non-negative"))
	}
	if c.Postgres.MaxConns < 1 || c.Postgres.MaxConns < c.Postgres.MinConns {
		errs = append(errs, errors.New("postgres.max_conns must be >= 1 and >= min_conns"))
	}

	if strings.TrimSpace(c.Redis.Addr) == "" {
		errs = append(errs, errors.New("redis.addr is required"))
	}
	if c.Redis.DB < 0 {
		errs = append(errs, errors.New("redis.db must be non-negative"))
	}

	if c.Admission.ClusterNodes < 1 {
		errs = append(errs, errors.New("admission.cluster_nodes must be >= 1"))
	}
	if c.Admission.DefaultMaxOutputTokens <= 0 {
		errs = append(errs, errors.New("admission.default_max_output_tokens must be positive"))
	}
	if c.Admission.LeaseTTL <= 0 {
		errs = append(errs, errors.New("admission.lease_ttl must be positive"))
	}
	if c.Admission.RedisTimeout <= 0 {
		errs = append(errs, errors.New("admission.redis_timeout must be positive"))
	}
	if c.Admission.FallbackCooldown <= 0 {
		errs = append(errs, errors.New("admission.fallback_cooldown must be positive"))
	}

	if c.Ledger.QueueSize <= 0 {
		errs = append(errs, errors.New("ledger.queue_size must be positive"))
	}
	if c.Ledger.BatchSize <= 0 {
		errs = append(errs, errors.New("ledger.batch_size must be positive"))
	}
	if c.Ledger.FlushInterval <= 0 {
		errs = append(errs, errors.New("ledger.flush_interval must be positive"))
	}

	keyBytes, err := DecodeMasterKey(c.Security.MasterKey)
	if err != nil {
		errs = append(errs, fmt.Errorf("security.master_key: %w", err))
	} else {
		c.Security.MasterKeyBytes = keyBytes
	}

	if len(strings.TrimSpace(c.Security.JWTSecret)) < 16 {
		errs = append(errs, errors.New("security.jwt_secret must be at least 16 characters"))
	}
	if c.Security.JWTTTL <= 0 {
		errs = append(errs, errors.New("security.jwt_ttl must be positive"))
	}

	return errors.Join(errs...)
}

// DecodeMasterKey decodes a 32-byte AES-256 master key encoded as 64 hex chars or base64.
func DecodeMasterKey(raw string) ([MasterKeySize]byte, error) {
	var out [MasterKeySize]byte
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out, errors.New("master key is empty")
	}

	var decoded []byte
	if len(trimmed) == MasterKeySize*2 {
		if b, err := hex.DecodeString(trimmed); err == nil {
			decoded = b
		}
	}
	if decoded == nil {
		for _, enc := range []*base64.Encoding{
			base64.StdEncoding,
			base64.RawStdEncoding,
			base64.URLEncoding,
			base64.RawURLEncoding,
		} {
			if b, err := enc.DecodeString(trimmed); err == nil {
				decoded = b
				break
			}
		}
	}
	if decoded == nil {
		return out, errors.New("must be 64-char hex or base64 encoded 32-byte key")
	}
	if len(decoded) != MasterKeySize {
		return out, fmt.Errorf("decoded key length is %d bytes, want %d", len(decoded), MasterKeySize)
	}
	copy(out[:], decoded)
	return out, nil
}

// Redacted returns a shallow copy with sensitive secrets and DSN passwords masked for safe diagnostics.
func (c Config) Redacted() Config {
	out := c
	out.Security.MasterKey = maskIfSet(out.Security.MasterKey)
	out.Security.MasterKeyBytes = [MasterKeySize]byte{}
	out.Security.JWTSecret = maskIfSet(out.Security.JWTSecret)
	out.Security.AdminPassword = maskIfSet(out.Security.AdminPassword)
	out.Redis.Password = maskIfSet(out.Redis.Password)
	out.Postgres.DSN = redactDSN(out.Postgres.DSN)
	return out
}

func maskIfSet(v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	return "***"
}

func redactDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return dsn
	}
	if _, hasPass := u.User.Password(); !hasPass {
		return dsn
	}
	u.User = url.UserPassword(u.User.Username(), "REDACTED")
	return u.String()
}
