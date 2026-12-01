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
		"GATEWAY_SERVER_LISTEN_ADDR": ":18080",
		"GATEWAY_ADMISSION_LEASE_TTL": "90s",
		"GATEWAY_REDIS_PASSWORD":      "redis-secret",
	}

	cfg, err := LoadFromBytes(yamlData, func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("LoadFromBytes failed: %v", err)
	}

	if cfg.Server.ListenAddr != ":18080" {
		t.Fatalf("ListenAddr = %q, want :18080", cfg.Server.ListenAddr)
	}
	if cfg.Server.DrainWait != 5*time.Second {
		t.Fatalf("DrainWait = %v, want 5s", cfg.Server.DrainWait)
	}
	if cfg.Admission.LeaseTTL != 90*time.Second {
		t.Fatalf("LeaseTTL = %v, want 90s", cfg.Admission.LeaseTTL)
	}
	if cfg.Admission.ClusterNodes != 2 {
		t.Fatalf("ClusterNodes = %d, want 2", cfg.Admission.ClusterNodes)
	}
	if cfg.Security.MasterKeyBytes[0] != 0x00 || cfg.Security.MasterKeyBytes[31] != 0x1f {
		t.Fatalf("unexpected MasterKeyBytes decoded: %x", cfg.Security.MasterKeyBytes)
	}

	redacted := cfg.Redacted()
	if redacted.Security.MasterKey != "***" || redacted.Security.JWTSecret != "***" || redacted.Redis.Password != "***" {
		t.Fatalf("Redacted did not mask secrets: %+v", redacted)
	}
	if redacted.Security.MasterKeyBytes != ([32]byte{}) {
		t.Fatal("Redacted left raw MasterKeyBytes populated")
	}
	if strings.Contains(redacted.Postgres.DSN, "secret") {
		t.Fatalf("Redacted leaked DSN password: %s", redacted.Postgres.DSN)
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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadFromBytes([]byte(tc.yaml), nil); err == nil {
				t.Fatalf("expected validation error for case %q", tc.name)
			}
		})
	}
}
