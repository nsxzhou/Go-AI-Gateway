package config

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

const testHexMasterKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func TestLoadFromBytesAndEnvOverride(t *testing.T) {
	yamlData := []byte(`
server:
  listen_addr: ":9090"
  drain_wait: 5s
postgres:
  dsn: "postgres://user:secret@localhost:5432/gateway_dev?sslmode=disable"
admission:
  cluster_nodes: 2
  default_max_output_tokens: 2048
security:
  master_key: "` + testHexMasterKey + `"
  jwt_secret: "yaml-jwt-secret-123456"
`)
	env := map[string]string{
		"GATEWAY_SERVER_LISTEN_ADDR":              ":18080",
		"GATEWAY_RELAY_FIRST_BYTE_TIMEOUT":        "45s",
		"GATEWAY_RELAY_MAX_REQUEST_BODY_BYTES":    "8388608",
		"GATEWAY_RELAY_SNAPSHOT_REFRESH_INTERVAL": "20s",
		"GATEWAY_RELAY_MAX_ATTEMPTS":              "4",
		"GATEWAY_RELAY_RETRY_BASE_BACKOFF":        "50ms",
		"GATEWAY_RELAY_RETRY_MAX_BACKOFF":         "2s",
		"GATEWAY_RELAY_CB_CONSECUTIVE_FAILURES":   "7",
		"GATEWAY_RELAY_CB_FAILURE_RATE_THRESHOLD": "0.6",
		"GATEWAY_RELAY_CB_OPEN_COOLDOWN":          "45s",
		"GATEWAY_ADMISSION_LEASE_TTL":             "90s",
		"GATEWAY_ADMISSION_REDIS_TIMEOUT":         "250ms",
		"GATEWAY_ADMISSION_FALLBACK_COOLDOWN":     "5s",
		"GATEWAY_LEDGER_QUEUE_SIZE":               "8192",
		"GATEWAY_LEDGER_BATCH_SIZE":               "256",
		"GATEWAY_LEDGER_FLUSH_INTERVAL":           "1s",
		"GATEWAY_REDIS_PASSWORD":                  "redis-secret",
		"GATEWAY_TELEMETRY_METRICS_ENABLED":       "false",
		"GATEWAY_TELEMETRY_PPROF_ENABLED":         "true",
		"GATEWAY_TELEMETRY_METRICS_BEARER_TOKEN":  "prom-scrape-secret",
	}

	cfg, err := LoadFromBytes(yamlData, func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("LoadFromBytes failed: %v", err)
	}

	if cfg.Telemetry.MetricsEnabled || !cfg.Telemetry.PprofEnabled || cfg.Telemetry.MetricsBearerToken != "prom-scrape-secret" {
		t.Fatalf("unexpected Telemetry config: %+v", cfg.Telemetry)
	}

	if cfg.Server.ListenAddr != ":18080" {
		t.Fatalf("ListenAddr = %q, want :18080", cfg.Server.ListenAddr)
	}
	if cfg.Server.DrainWait != 5*time.Second {
		t.Fatalf("DrainWait = %v, want 5s", cfg.Server.DrainWait)
	}
	if cfg.Relay.DialTimeout != 5*time.Second {
		t.Fatalf("Relay.DialTimeout = %v, want 5s default", cfg.Relay.DialTimeout)
	}
	if cfg.Relay.FirstByteTimeout != 45*time.Second {
		t.Fatalf("Relay.FirstByteTimeout = %v, want 45s", cfg.Relay.FirstByteTimeout)
	}
	if cfg.Relay.HeartbeatInterval != 15*time.Second {
		t.Fatalf("Relay.HeartbeatInterval = %v, want 15s default", cfg.Relay.HeartbeatInterval)
	}
	if cfg.Relay.MaxRequestBodyBytes != 8388608 {
		t.Fatalf("Relay.MaxRequestBodyBytes = %d, want 8388608", cfg.Relay.MaxRequestBodyBytes)
	}
	if cfg.Relay.SnapshotRefreshInterval != 20*time.Second {
		t.Fatalf("Relay.SnapshotRefreshInterval = %v, want 20s", cfg.Relay.SnapshotRefreshInterval)
	}
	if cfg.Relay.MaxAttempts != 4 || cfg.Relay.RetryBaseBackoff != 50*time.Millisecond || cfg.Relay.RetryMaxBackoff != 2*time.Second {
		t.Fatalf("unexpected Relay retry config: %+v", cfg.Relay)
	}
	if cfg.Relay.CircuitBreaker.ConsecutiveFailures != 7 || cfg.Relay.CircuitBreaker.FailureRateThreshold != 0.6 || cfg.Relay.CircuitBreaker.OpenCooldown != 45*time.Second {
		t.Fatalf("unexpected CircuitBreaker config: %+v", cfg.Relay.CircuitBreaker)
	}
	if cfg.Relay.CircuitBreaker.HalfOpenMaxProbes != 2 || cfg.Relay.CircuitBreaker.HalfOpenSuccessThreshold != 2 {
		t.Fatalf("unexpected default HalfOpen CircuitBreaker config: %+v", cfg.Relay.CircuitBreaker)
	}
	if cfg.Admission.LeaseTTL != 90*time.Second {
		t.Fatalf("LeaseTTL = %v, want 90s", cfg.Admission.LeaseTTL)
	}
	if cfg.Admission.RedisTimeout != 250*time.Millisecond {
		t.Fatalf("RedisTimeout = %v, want 250ms", cfg.Admission.RedisTimeout)
	}
	if cfg.Admission.FallbackCooldown != 5*time.Second {
		t.Fatalf("FallbackCooldown = %v, want 5s", cfg.Admission.FallbackCooldown)
	}
	if cfg.Admission.ClusterNodes != 2 {
		t.Fatalf("ClusterNodes = %d, want 2", cfg.Admission.ClusterNodes)
	}
	if cfg.Ledger.QueueSize != 8192 || cfg.Ledger.BatchSize != 256 || cfg.Ledger.FlushInterval != time.Second {
		t.Fatalf("unexpected Ledger config: %+v", cfg.Ledger)
	}
	if cfg.Security.MasterKeyBytes[0] != 0x00 || cfg.Security.MasterKeyBytes[31] != 0x1f {
		t.Fatalf("unexpected MasterKeyBytes decoded: %x", cfg.Security.MasterKeyBytes)
	}

	redacted := cfg.Redacted()
	if redacted.Security.MasterKey != "***" || redacted.Security.JWTSecret != "***" || redacted.Redis.Password != "***" || redacted.Telemetry.MetricsBearerToken != "***" {
		t.Fatalf("Redacted did not mask secrets: %+v", redacted)
	}
	if redacted.Security.MasterKeyBytes != ([32]byte{}) {
		t.Fatal("Redacted left raw MasterKeyBytes populated")
	}
	if strings.Contains(redacted.Postgres.DSN, "secret") {
		t.Fatalf("Redacted leaked DSN password: %s", redacted.Postgres.DSN)
	}

	kvCfg := Config{
		Postgres: PostgresConfig{DSN: "host=127.0.0.1 port=5432 user=gateway password='my secret' dbname=gw sslmode=disable"},
	}.Redacted()
	if strings.Contains(kvCfg.Postgres.DSN, "my secret") || !strings.Contains(kvCfg.Postgres.DSN, "password=REDACTED") {
		t.Fatalf("Redacted did not mask KV DSN password: %s", kvCfg.Postgres.DSN)
	}
}

func TestDecodeMasterKeyFormats(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 1)
	}

	b64Key, err := DecodeMasterKey(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatalf("base64 decode failed: %v", err)
	}
	for i := range raw {
		if b64Key[i] != raw[i] {
			t.Fatalf("mismatch at byte %d: got %d want %d", i, b64Key[i], raw[i])
		}
	}

	rawB64Key, err := DecodeMasterKey(base64.RawStdEncoding.EncodeToString(raw))
	if err != nil || rawB64Key != b64Key {
		t.Fatalf("raw base64 decode failed: err=%v", err)
	}

	for _, bad := range []string{"", "not-hex-or-base64!", "abcd", base64.StdEncoding.EncodeToString([]byte("too-short"))} {
		if _, err := DecodeMasterKey(bad); err == nil {
			t.Fatalf("expected error for bad master key %q", bad)
		}
	}
}

func TestLoadFromBytesFailFastValidation(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "missing dsn and keys",
			yaml: "server:\n  listen_addr: ':8080'\n",
		},
		{
			name: "invalid cluster nodes",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nadmission:\n  cluster_nodes: 0\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n",
		},
		{
			name: "short jwt secret",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: 'short'\n",
		},
		{
			name: "invalid relay body limit",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nrelay:\n  max_request_body_bytes: 0\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n",
		},
		{
			name: "invalid admission redis timeout",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nadmission:\n  redis_timeout: 0s\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n",
		},
		{
			name: "invalid ledger queue size",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nledger:\n  queue_size: 0\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n",
		},
		{
			name: "invalid relay max attempts",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nrelay:\n  max_attempts: 0\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n",
		},
		{
			name: "invalid relay backoff order",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nrelay:\n  retry_base_backoff: 2s\n  retry_max_backoff: 500ms\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n",
		},
		{
			name: "invalid circuit breaker failure rate",
			yaml: "postgres:\n  dsn: 'postgres://localhost/db'\nrelay:\n  circuit_breaker:\n    failure_rate_threshold: 1.5\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadFromBytes([]byte(tc.yaml), nil); err == nil {
				t.Fatalf("expected validation error for case %q", tc.name)
			}
		})
	}

	t.Run("default telemetry flags and invalid bool env", func(t *testing.T) {
		validYAML := "postgres:\n  dsn: 'postgres://localhost/db'\nsecurity:\n  master_key: '" + testHexMasterKey + "'\n  jwt_secret: '0123456789abcdef'\n"
		cfg, err := LoadFromBytes([]byte(validYAML), nil)
		if err != nil {
			t.Fatalf("LoadFromBytes failed: %v", err)
		}
		if !cfg.Telemetry.MetricsEnabled || cfg.Telemetry.PprofEnabled || cfg.Telemetry.MetricsBearerToken != "" {
			t.Fatalf("unexpected default telemetry config: %+v", cfg.Telemetry)
		}
		_, err = LoadFromBytes([]byte(validYAML), func(k string) string {
			if k == "GATEWAY_TELEMETRY_PPROF_ENABLED" {
				return "not-a-bool"
			}
			return ""
		})
		if err == nil {
			t.Fatal("expected error for invalid boolean telemetry env")
		}
	})
}
