package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type runnerConfig struct {
	GoURL            string
	PyURL            string
	RedisAddr        string
	AdminUser        string
	AdminPass        string
	MockUpstreamURL  string
	MockTTFT         time.Duration
	ConcurrencyCSV   string
	Multiplier       int
	DisconnectCount  int
	LeaseTTL         time.Duration
	GoContainer      string
	PyContainer      string
	DockerSock       string
	OutDir           string
}

type latencyStats struct {
	TotalRequests int            `json:"total_requests"`
	SuccessCount  int            `json:"success_count"`
	ErrorCount    int            `json:"error_count"`
	ErrorBreakdown map[string]int `json:"error_breakdown,omitempty"`
	P50AddedMs    float64        `json:"p50_added_ms"`
	P95AddedMs    float64        `json:"p95_added_ms"`
	P99AddedMs    float64        `json:"p99_added_ms"`
	P95TotalMs    float64        `json:"p95_total_ms"`
	P99TotalMs    float64        `json:"p99_total_ms"`
	PeakRSSMiB    float64        `json:"peak_rss_mib"`
	DurationSec   float64        `json:"duration_sec"`
}

type ladderResult struct {
	Concurrency int          `json:"concurrency"`
	Endpoint    string       `json:"endpoint"`
	Mode        string       `json:"mode"`
	Go          latencyStats `json:"go_gateway"`
	FastAPI     *latencyStats `json:"fastapi_baseline,omitempty"`
}

type leakCheckResult struct {
	DisconnectStreams      int     `json:"disconnect_streams"`
	BaselineGoroutines     int     `json:"baseline_goroutines"`
	PostDisconnectGoroutines int   `json:"post_disconnect_goroutines"`
	ActiveSSEStreamsAfter  int64   `json:"active_sse_streams_after"`
	GoroutineZeroed        bool    `json:"goroutine_zeroed"`
	InjectedExpiredLeases  int     `json:"injected_expired_leases"`
	MetricsSweptDelta      float64 `json:"metrics_swept_delta"`
	QuotaRecoveryAccurate  bool    `json:"quota_recovery_accurate"`
}

type benchmarkReport struct {
	GeneratedAt string          `json:"generated_at"`
	Hardware    string          `json:"hardware"`
	MockTTFTMs  float64         `json:"mock_ttft_ms"`
	Ladder      []ladderResult  `json:"ladder"`
	DualProto   []ladderResult  `json:"dual_protocol"`
	LeakCheck   leakCheckResult `json:"leak_and_lease_check"`
}

func main() {
	cfg := runnerConfig{
		GoURL:           "http://127.0.0.1:18080",
		PyURL:           "http://127.0.0.1:18081",
		RedisAddr:       "127.0.0.1:16379",
		AdminUser:       "admin",
		AdminPass:       "bench-admin-password-123",
		MockUpstreamURL: "http://mock-upstream:8090/v1",
		MockTTFT:        500 * time.Millisecond,
		ConcurrencyCSV:  "200,500,1000",
		Multiplier:      2,
		DisconnectCount: 200,
		LeaseTTL:        2 * time.Second,
		GoContainer:     "gateway-bench-go-gateway-1",
		PyContainer:     "gateway-bench-fastapi-baseline-1",
		DockerSock:      "/var/run/docker.sock",
		OutDir:          "bench/results",
	}
	flag.StringVar(&cfg.GoURL, "go-url", cfg.GoURL, "Go gateway base URL")
	flag.StringVar(&cfg.PyURL, "py-url", cfg.PyURL, "FastAPI baseline base URL (empty to skip)")
	flag.StringVar(&cfg.RedisAddr, "redis-addr", cfg.RedisAddr, "Redis address for lease recovery test")
	flag.StringVar(&cfg.AdminUser, "admin-user", cfg.AdminUser, "Admin username")
	flag.StringVar(&cfg.AdminPass, "admin-pass", cfg.AdminPass, "Admin password")
	flag.StringVar(&cfg.MockUpstreamURL, "mock-upstream-url", cfg.MockUpstreamURL, "Upstream URL visible to gateway containers")
	flag.DurationVar(&cfg.MockTTFT, "mock-ttft", cfg.MockTTFT, "Fixed TTFT injected by mock-upstream")
	flag.StringVar(&cfg.ConcurrencyCSV, "concurrency", cfg.ConcurrencyCSV, "Comma-separated concurrency levels")
	flag.IntVar(&cfg.Multiplier, "multiplier", cfg.Multiplier, "Requests per concurrency level multiplier")
	flag.IntVar(&cfg.DisconnectCount, "disconnect-count", cfg.DisconnectCount, "Concurrent SSE streams for abrupt disconnect check")
	flag.DurationVar(&cfg.LeaseTTL, "lease-ttl", cfg.LeaseTTL, "Configured Redis lease TTL for recovery test")
	flag.StringVar(&cfg.GoContainer, "go-container", cfg.GoContainer, "Docker container name for Go Peak RSS sampling")
	flag.StringVar(&cfg.PyContainer, "py-container", cfg.PyContainer, "Docker container name for FastAPI Peak RSS sampling")
	flag.StringVar(&cfg.DockerSock, "docker-sock", cfg.DockerSock, "Docker Unix socket path for container RSS stats")
	flag.StringVar(&cfg.OutDir, "out-dir", cfg.OutDir, "Directory for benchmark JSON/Markdown output")
	flag.Parse()

	if err := run(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "bench runner error: %v\n", err)
		os.Exit(1)
	}
}

func run(cfg runnerConfig) error {
	levels, err := parseConcurrencyCSV(cfg.ConcurrencyCSV)
	if err != nil {
		return err
	}

	httpClient := newBenchHTTPClient()
	if err := waitReady(httpClient, cfg.GoURL+"/readyz", 30*time.Second); err != nil {
		return fmt.Errorf("go gateway not ready: %w", err)
	}
	if cfg.PyURL != "" {
		if err := waitReady(httpClient, cfg.PyURL+"/readyz", 30*time.Second); err != nil {
			return fmt.Errorf("fastapi baseline not ready: %w", err)
		}
	}

	seeded, err := seedFixtures(httpClient, cfg)
	if err != nil {
		return fmt.Errorf("seed fixtures: %w", err)
	}
	if err := waitInferenceWarmup(httpClient, cfg.GoURL, seeded.LoadVK); err != nil {
		return fmt.Errorf("go gateway warmup failed: %w", err)
	}
	if cfg.PyURL != "" {
		if err := waitInferenceWarmup(httpClient, cfg.PyURL, seeded.LoadVK); err != nil {
			return fmt.Errorf("fastapi warmup failed: %w", err)
		}
	}

	report := benchmarkReport{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Hardware:    describeHardware(),
		MockTTFTMs:  float64(cfg.MockTTFT) / float64(time.Millisecond),
	}

	// 1. Concurrency ladder: Go vs FastAPI on /v1/chat/completions
	for _, c := range levels {
		totalReqs := max(c, c*cfg.Multiplier)
		fmt.Printf("[bench] Chat Completions concurrency=%d requests=%d -> Go\n", c, totalReqs)
		goStats := runSSELoad(httpClient, cfg.GoURL+"/v1/chat/completions", seeded.LoadVK, "bench-dual", false, c, totalReqs, cfg.MockTTFT, cfg.GoContainer, cfg.DockerSock)

		row := ladderResult{
			Concurrency: c,
			Endpoint:    "/v1/chat/completions",
			Mode:        "passthrough",
			Go:          goStats,
		}
		if cfg.PyURL != "" {
			fmt.Printf("[bench] Chat Completions concurrency=%d requests=%d -> FastAPI\n", c, totalReqs)
			pyStats := runSSELoad(httpClient, cfg.PyURL+"/v1/chat/completions", seeded.LoadVK, "bench-dual", false, c, totalReqs, cfg.MockTTFT, cfg.PyContainer, cfg.DockerSock)
			row.FastAPI = &pyStats
		}
		report.Ladder = append(report.Ladder, row)
	}

	// 2. Dual-protocol coverage: /v1/responses passthrough + Go cross-protocol translation
	dualLevels := []int{200}
	if slices.Contains(levels, 500) {
		dualLevels = append(dualLevels, 500)
	}
	for _, c := range dualLevels {
		totalReqs := max(c, c*cfg.Multiplier)
		fmt.Printf("[bench] Responses passthrough concurrency=%d -> Go\n", c)
		goResp := runSSELoad(httpClient, cfg.GoURL+"/v1/responses", seeded.LoadVK, "bench-dual", true, c, totalReqs, cfg.MockTTFT, cfg.GoContainer, cfg.DockerSock)
		rowPass := ladderResult{
			Concurrency: c,
			Endpoint:    "/v1/responses",
			Mode:        "passthrough",
			Go:          goResp,
		}
		if cfg.PyURL != "" {
			fmt.Printf("[bench] Responses passthrough concurrency=%d -> FastAPI\n", c)
			pyResp := runSSELoad(httpClient, cfg.PyURL+"/v1/responses", seeded.LoadVK, "bench-dual", true, c, totalReqs, cfg.MockTTFT, cfg.PyContainer, cfg.DockerSock)
			rowPass.FastAPI = &pyResp
		}
		report.DualProto = append(report.DualProto, rowPass)

		fmt.Printf("[bench] Responses -> Chat translation concurrency=%d -> Go\n", c)
		goTrans := runSSELoad(httpClient, cfg.GoURL+"/v1/responses", seeded.LoadVK, "bench-translate", true, c, totalReqs, cfg.MockTTFT, cfg.GoContainer, cfg.DockerSock)
		report.DualProto = append(report.DualProto, ladderResult{
			Concurrency: c,
			Endpoint:    "/v1/responses",
			Mode:        "translate_to_chat",
			Go:          goTrans,
		})
	}

	// 3. Abrupt disconnect goroutine zeroing & expired lease recovery accuracy
	fmt.Printf("[bench] Running disconnect (%d streams) & lease recovery check...\n", cfg.DisconnectCount)
	leakRes, err := verifyDisconnectAndLeaseRecovery(httpClient, cfg, seeded)
	if err != nil {
		return fmt.Errorf("disconnect/lease check failed: %w", err)
	}
	report.LeakCheck = leakRes

	if err := writeReportFiles(cfg.OutDir, report); err != nil {
		return err
	}
	if !leakRes.GoroutineZeroed || !leakRes.QuotaRecoveryAccurate {
		return fmt.Errorf("leak or lease recovery verification failed: %+v", leakRes)
	}
	return nil
}

func newBenchHTTPClient() *http.Client {
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        4096,
		MaxIdleConnsPerHost: 2048,
		IdleConnTimeout:     90 * time.Second,
	}
	return &http.Client{Transport: tr}
}

type seededFixtures struct {
	LoadVK        string
	LeaseTenantID string
	LeaseVK       string
}

func seedFixtures(client *http.Client, cfg runnerConfig) (seededFixtures, error) {
	loginBody, _ := json.Marshal(map[string]string{
		"username": cfg.AdminUser,
		"password": cfg.AdminPass,
	})
	resp, err := client.Post(cfg.GoURL+"/admin/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		return seededFixtures{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return seededFixtures{}, fmt.Errorf("admin login status=%d body=%s", resp.StatusCode, string(b))
	}
	var token string
	for _, c := range resp.Cookies() {
		if c.Name == "gw_admin_token" {
			token = c.Value
			break
		}
	}
	if token == "" {
		return seededFixtures{}, fmt.Errorf("missing gw_admin_token cookie after login")
	}

	chDualID, err := ensureChannel(client, cfg.GoURL, token, "bench-mock-dual", cfg.MockUpstreamURL, "dual")
	if err != nil {
		return seededFixtures{}, err
	}
	chChatID, err := ensureChannel(client, cfg.GoURL, token, "bench-mock-chat", cfg.MockUpstreamURL, "chat_completions_only")
	if err != nil {
		return seededFixtures{}, err
	}
	mDualID, err := ensureModel(client, cfg.GoURL, token, "bench-dual")
	if err != nil {
		return seededFixtures{}, err
	}
	mTransID, err := ensureModel(client, cfg.GoURL, token, "bench-translate")
	if err != nil {
		return seededFixtures{}, err
	}
	if err := ensureRoute(client, cfg.GoURL, token, mDualID, chDualID); err != nil {
		return seededFixtures{}, err
	}
	if err := ensureRoute(client, cfg.GoURL, token, mTransID, chChatID); err != nil {
		return seededFixtures{}, err
	}

	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	loadTenantID, err := createTenant(client, cfg.GoURL, token, "bench-load-"+suffix, nil, 0, 100000)
	if err != nil {
		return seededFixtures{}, err
	}
	loadVK, err := createVirtualKey(client, cfg.GoURL, token, loadTenantID, "bench-load-vk-"+suffix)
	if err != nil {
		return seededFixtures{}, err
	}

	// Lease test tenant has exact quota for 50 * 4100 = 205000 tokens.
	capTokens := int64(50 * 4100)
	leaseTenantID, err := createTenant(client, cfg.GoURL, token, "bench-lease-"+suffix, &capTokens, 0, 10000)
	if err != nil {
		return seededFixtures{}, err
	}
	leaseVK, err := createVirtualKey(client, cfg.GoURL, token, leaseTenantID, "bench-lease-vk-"+suffix)
	if err != nil {
		return seededFixtures{}, err
	}

	return seededFixtures{
		LoadVK:        loadVK,
		LeaseTenantID: leaseTenantID,
		LeaseVK:       leaseVK,
	}, nil
}

func adminJSON(client *http.Client, method, url, token string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	rawResp, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s status=%d body=%s", method, url, resp.StatusCode, string(rawResp))
	}
	if out != nil {
		return json.Unmarshal(rawResp, out)
	}
	return nil
}

func ensureChannel(client *http.Client, baseURL, token, name, upstreamURL, mode string) (string, error) {
	var list struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := adminJSON(client, http.MethodGet, baseURL+"/admin/v1/channels", token, nil, &list); err != nil {
		return "", err
	}
	for _, item := range list.Data {
		if item.Name == name {
			return item.ID, nil
		}
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err := adminJSON(client, http.MethodPost, baseURL+"/admin/v1/channels", token, map[string]any{
		"name":          name,
		"base_url":      upstreamURL,
		"protocol_mode": mode,
		"api_key":       "sk-bench-mock-key",
		"enabled":       true,
	}, &created)
	return created.Data.ID, err
}

func ensureModel(client *http.Client, baseURL, token, name string) (string, error) {
	var list struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := adminJSON(client, http.MethodGet, baseURL+"/admin/v1/models", token, nil, &list); err != nil {
		return "", err
	}
	for _, item := range list.Data {
		if item.Name == name {
			return item.ID, nil
		}
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err := adminJSON(client, http.MethodPost, baseURL+"/admin/v1/models", token, map[string]any{
		"name":    name,
		"enabled": true,
	}, &created)
	return created.Data.ID, err
}

func ensureRoute(client *http.Client, baseURL, token, modelID, channelID string) error {
	var list struct {
		Data []struct {
			ModelID   string `json:"model_id"`
			ChannelID string `json:"channel_id"`
		} `json:"data"`
	}
	if err := adminJSON(client, http.MethodGet, baseURL+"/admin/v1/routes?model_id="+modelID, token, nil, &list); err != nil {
		return err
	}
	for _, rt := range list.Data {
		if rt.ModelID == modelID && rt.ChannelID == channelID {
			return nil
		}
	}
	return adminJSON(client, http.MethodPost, baseURL+"/admin/v1/routes", token, map[string]any{
		"model_id":   modelID,
		"channel_id": channelID,
		"priority":   0,
		"weight":     100,
		"enabled":    true,
	}, nil)
}

func createTenant(client *http.Client, baseURL, token, name string, totalQuota *int64, tpm int64, maxSingle int32) (string, error) {
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err := adminJSON(client, http.MethodPost, baseURL+"/admin/v1/tenants", token, map[string]any{
		"name":                      name,
		"total_quota_tokens":        totalQuota,
		"tpm_limit":                 tpm,
		"max_single_request_tokens": maxSingle,
		"status":                    "active",
	}, &created)
	return created.Data.ID, err
}

func createVirtualKey(client *http.Client, baseURL, token, tenantID, name string) (string, error) {
	var created struct {
		Data struct {
			SecretKey string `json:"secret_key"`
		} `json:"data"`
	}
	err := adminJSON(client, http.MethodPost, baseURL+"/admin/v1/virtual-keys", token, map[string]any{
		"tenant_id":      tenantID,
		"name":           name,
		"allowed_models": []string{"*"},
		"rpm_limit":      0,
		"status":         "active",
	}, &created)
	return created.Data.SecretKey, err
}

func waitReady(client *http.Client, url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for %s", url)
}

func waitInferenceWarmup(client *http.Client, baseURL, vk string) error {
	payload := []byte(`{"model":"bench-dual","stream":false,"max_tokens":32,"messages":[{"role":"user","content":"warmup"}]}`)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/v1/chat/completions", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+vk)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("warmup request did not succeed on %s", baseURL)
}

func runSSELoad(
	client *http.Client,
	targetURL, vk, model string,
	isResponses bool,
	concurrency, totalRequests int,
	mockTTFT time.Duration,
	containerName string,
	dockerSock string,
) latencyStats {
	var reqBody []byte
	if isResponses {
		reqBody, _ = json.Marshal(map[string]any{
			"model":             model,
			"stream":            true,
			"max_output_tokens": 256,
			"input":             "benchmark prompt",
		})
	} else {
		reqBody, _ = json.Marshal(map[string]any{
			"model":      model,
			"stream":     true,
			"max_tokens": 256,
			"messages":   []map[string]string{{"role": "user", "content": "benchmark prompt"}},
		})
	}

	stopRSS := make(chan struct{})
	var peakRSSBytes atomic.Int64
	var rssWG sync.WaitGroup
	if containerName != "" {
		rssWG.Add(1)
		go func() {
			defer rssWG.Done()
			sampleContainerRSSLoop(containerName, dockerSock, stopRSS, &peakRSSBytes)
		}()
	}

	jobs := make(chan struct{}, totalRequests)
	for range totalRequests {
		jobs <- struct{}{}
	}
	close(jobs)

	var mu sync.Mutex
	totalTTFTs := make([]float64, 0, totalRequests)
	addedTTFTs := make([]float64, 0, totalRequests)
	errCounts := make(map[string]int)
	var errCount atomic.Int64

	started := time.Now()
	var wg sync.WaitGroup
	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range jobs {
				ttft, err := executeOneSSE(client, targetURL, vk, reqBody)
				if err != nil {
					errCount.Add(1)
					mu.Lock()
					errCounts[err.Error()]++
					mu.Unlock()
					continue
				}
				totalMs := float64(ttft) / float64(time.Millisecond)
				addedMs := max(0.0, float64(ttft-mockTTFT)/float64(time.Millisecond))
				mu.Lock()
				totalTTFTs = append(totalTTFTs, totalMs)
				addedTTFTs = append(addedTTFTs, addedMs)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(started)

	close(stopRSS)
	rssWG.Wait()

	var breakdown map[string]int
	if len(errCounts) > 0 {
		breakdown = errCounts
		fmt.Printf("[bench] errors for %s (c=%d): %v\n", targetURL, concurrency, errCounts)
	}

	return latencyStats{
		TotalRequests:  totalRequests,
		SuccessCount:   len(totalTTFTs),
		ErrorCount:     int(errCount.Load()),
		ErrorBreakdown: breakdown,
		P50AddedMs:     percentile(addedTTFTs, 0.50),
		P95AddedMs:    percentile(addedTTFTs, 0.95),
		P99AddedMs:    percentile(addedTTFTs, 0.99),
		P95TotalMs:     percentile(totalTTFTs, 0.95),
		P99TotalMs:     percentile(totalTTFTs, 0.99),
		PeakRSSMiB:     math.Round((float64(peakRSSBytes.Load())/(1024.0*1024.0))*10) / 10,
		DurationSec:    elapsed.Seconds(),
	}
}

func executeOneSSE(client *http.Client, targetURL, vk string, body []byte) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+vk)
	req.Header.Set("Content-Type", "application/json")

	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return 0, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}

	br := bufio.NewReaderSize(resp.Body, 8192)
	var firstTTFT time.Duration
	gotFirst := false
	for {
		line, rerr := br.ReadString('\n')
		trimmed := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trimmed, "data:") {
			payload := strings.TrimSpace(trimmed[5:])
			if payload != "" && payload != "[DONE]" && !gotFirst {
				firstTTFT = time.Since(started)
				gotFirst = true
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return 0, rerr
		}
	}
	if !gotFirst {
		return 0, fmt.Errorf("empty SSE stream")
	}
	return firstTTFT, nil
}

func verifyDisconnectAndLeaseRecovery(client *http.Client, cfg runnerConfig, seeded seededFixtures) (leakCheckResult, error) {
	var res leakCheckResult
	res.DisconnectStreams = cfg.DisconnectCount

	// Close keepalive pools from earlier load phases so baseline goroutines reflect idle server baseline.
	client.CloseIdleConnections()
	time.Sleep(500 * time.Millisecond)
	baseG, err := fetchGoroutineCount(client, cfg.GoURL+"/debug/pprof/goroutine?debug=1")
	if err != nil {
		return res, err
	}
	res.BaselineGoroutines = baseG

	sweptBefore, _, err := fetchMetricsCounters(client, cfg.GoURL+"/metrics")
	if err != nil {
		return res, err
	}

	// Open N SSE streams simultaneously and cancel TCP connection after reading 3 chunks.
	payload := []byte(`{"model":"bench-dual","stream":true,"max_tokens":256,"messages":[{"role":"user","content":"disconnect test"}]}`)
	var wg sync.WaitGroup
	for range cfg.DisconnectCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, cfg.GoURL+"/v1/chat/completions", bytes.NewReader(payload))
			req.Header.Set("Authorization", "Bearer "+seeded.LoadVK)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			br := bufio.NewReader(resp.Body)
			chunks := 0
			for chunks < 3 {
				line, rerr := br.ReadString('\n')
				if strings.HasPrefix(line, "data:") && !strings.Contains(line, "[DONE]") {
					chunks++
				}
				if rerr != nil {
					break
				}
			}
			cancel()
			_ = resp.Body.Close()
		}()
	}
	wg.Wait()
	client.CloseIdleConnections()

	// Poll up to 6s for active SSE streams == 0 and zero relay/SSE goroutines in pprof.
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		_, activeStreams, err := fetchMetricsCounters(client, cfg.GoURL+"/metrics")
		if err == nil {
			res.ActiveSSEStreamsAfter = activeStreams
		}
		gCount, leakedRelay, gErr := inspectGoroutines(client, cfg.GoURL+"/debug/pprof/goroutine?debug=1")
		if gErr == nil {
			res.PostDisconnectGoroutines = gCount
			if res.ActiveSSEStreamsAfter == 0 && leakedRelay == 0 {
				res.GoroutineZeroed = true
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}

	// Part B: Verify Redis Lua expired Reservation lease sweep recovery (50 leases * 4100 = 205000 = tenant total_quota_tokens).
	const injected = 50
	res.InjectedExpiredLeases = injected
	if err := injectUncommittedLeases(cfg.RedisAddr, seeded.LeaseTenantID, injected, 4100, cfg.LeaseTTL.Milliseconds(), 205000); err != nil {
		return res, fmt.Errorf("inject uncommitted leases: %w", err)
	}

	// Confirm quota is currently blocked (HTTP 429).
	probeReqBody := []byte(`{"model":"bench-dual","stream":false,"max_tokens":4096,"messages":[{"role":"user","content":"hi"}]}`)
	status429, err := postInferenceStatus(client, cfg.GoURL+"/v1/chat/completions", seeded.LeaseVK, probeReqBody)
	if err != nil || status429 != http.StatusTooManyRequests {
		return res, fmt.Errorf("expected 429 while leases active, got status=%d err=%v", status429, err)
	}

	// Wait past LeaseTTL (default 2s) + 1s buffer, then trigger two Reserve calls (32-item bounded sweep per call).
	time.Sleep(cfg.LeaseTTL + 1200*time.Millisecond)
	st1, err := postInferenceStatus(client, cfg.GoURL+"/v1/chat/completions", seeded.LeaseVK, probeReqBody)
	if err != nil || st1 != http.StatusOK {
		return res, fmt.Errorf("expected 200 after lease expiry sweep #1, got status=%d err=%v", st1, err)
	}
	st2, err := postInferenceStatus(client, cfg.GoURL+"/v1/chat/completions", seeded.LeaseVK, probeReqBody)
	if err != nil || st2 != http.StatusOK {
		return res, fmt.Errorf("expected 200 after lease expiry sweep #2, got status=%d err=%v", st2, err)
	}

	sweptAfter, _, err := fetchMetricsCounters(client, cfg.GoURL+"/metrics")
	if err != nil {
		return res, err
	}
	res.MetricsSweptDelta = sweptAfter - sweptBefore
	res.QuotaRecoveryAccurate = res.MetricsSweptDelta >= float64(injected)
	return res, nil
}

func postInferenceStatus(client *http.Client, url, vk string, body []byte) (int, error) {
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+vk)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func fetchGoroutineCount(client *http.Client, url string) (int, error) {
	total, _, err := inspectGoroutines(client, url)
	return total, err
}

func inspectGoroutines(client *http.Client, url string) (total int, relayActive int, err error) {
	resp, err := client.Get(url)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, 0, err
	}
	body := string(b)
	parsedTotal := false
	for line := range strings.SplitSeq(body, "\n") {
		if !parsedTotal && strings.HasPrefix(line, "goroutine profile: total ") {
			nStr := strings.TrimSpace(strings.TrimPrefix(line, "goroutine profile: total "))
			n, convErr := strconv.Atoi(nStr)
			if convErr == nil {
				total = n
				parsedTotal = true
			}
		}
		if strings.Contains(line, "internal/relay.") &&
			(strings.Contains(line, "streamUpstreamSSE") || strings.Contains(line, "HandleInference") || strings.Contains(line, "doRequestWithPreByteTimeout")) {
			relayActive++
		}
	}
	if !parsedTotal {
		return 0, 0, fmt.Errorf("could not parse goroutine total from %s", url)
	}
	return total, relayActive, nil
}

func fetchMetricsCounters(client *http.Client, url string) (swept float64, activeSSE int64, err error) {
	resp, err := client.Get(url)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, 0, err
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if strings.HasPrefix(line, "gateway_redis_lease_swept_total ") {
			v, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "gateway_redis_lease_swept_total ")), 64)
			swept = v
		}
		if strings.HasPrefix(line, "gateway_active_sse_streams ") {
			v, _ := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "gateway_active_sse_streams ")), 64)
			activeSSE = int64(v)
		}
	}
	return swept, activeSSE, nil
}

// injectUncommittedLeases mirrors Reserve without Commit using raw RESP2 over TCP so bench/go.mod needs zero external deps.
func injectUncommittedLeases(redisAddr, tenantID string, count int, reservedPerLease, ttlMs, totalCap int64) error {
	conn, err := net.DialTimeout("tcp", redisAddr, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(conn)

	const lua = `
local quotaKey = KEYS[1]
local expKey   = KEYS[2]
local leaseKey = KEYS[3]
local lease_id = ARGV[1]
local reserved = tonumber(ARGV[2])
local ttl_ms   = tonumber(ARGV[3])
local cap      = tonumber(ARGV[4])

local t = redis.call('TIME')
local now_ms = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
if redis.call('EXISTS', quotaKey) == 0 then
    redis.call('HSET', quotaKey, 'remaining', cap, 'total_cap', cap, 'active_reserved', 0)
end
local qv = redis.call('HMGET', quotaKey, 'remaining', 'active_reserved')
local rem = math.max(0, (tonumber(qv[1]) or 0) - reserved)
local act = (tonumber(qv[2]) or 0) + reserved
redis.call('HSET', quotaKey, 'remaining', rem, 'total_cap', cap, 'active_reserved', act)
local exp_at = now_ms + ttl_ms
redis.call('HSET', leaseKey, 'reserved_tokens', reserved, 'expire_at_ms', exp_at)
redis.call('PEXPIRE', leaseKey, ttl_ms + 60000)
redis.call('ZADD', expKey, exp_at, lease_id .. ':' .. tostring(reserved))
return 1
`
	quotaKey := "gw:quota:{" + tenantID + "}"
	expKey := "gw:leases:exp:{" + tenantID + "}"
	for i := range count {
		lid := randomHexID() + "-" + strconv.Itoa(i)
		leaseKey := "gw:lease:{" + tenantID + "}:" + lid
		if err := writeRESP(conn,
			"EVAL", lua, "3", quotaKey, expKey, leaseKey,
			lid, strconv.FormatInt(reservedPerLease, 10), strconv.FormatInt(ttlMs, 10), strconv.FormatInt(totalCap, 10),
		); err != nil {
			return err
		}
		reply, rerr := br.ReadString('\n')
		if rerr != nil {
			return rerr
		}
		if strings.HasPrefix(reply, "-") {
			return fmt.Errorf("redis eval error: %s", strings.TrimSpace(reply))
		}
	}
	return nil
}

func writeRESP(w io.Writer, args ...string) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&buf, "$%d\r\n%s\r\n", len(a), a)
	}
	_, err := w.Write(buf.Bytes())
	return err
}

func randomHexID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%x", binary.BigEndian.Uint64(b[:]))
}

func sampleContainerRSSLoop(container, dockerSock string, stop <-chan struct{}, peakBytes *atomic.Int64) {
	var sockClient *http.Client
	if dockerSock != "" {
		if _, err := os.Stat(dockerSock); err == nil {
			sockClient = &http.Client{
				Timeout: 2 * time.Second,
				Transport: &http.Transport{
					DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
						return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", dockerSock)
					},
				},
			}
		}
	}

	record := func(v int64) {
		if v <= 0 {
			return
		}
		for {
			cur := peakBytes.Load()
			if v <= cur || peakBytes.CompareAndSwap(cur, v) {
				break
			}
		}
	}

	sample := func() {
		if sockClient != nil {
			resp, err := sockClient.Get("http://localhost/containers/" + container + "/stats?stream=false&one-shot=true")
			if err == nil {
				var st struct {
					MemoryStats struct {
						Usage int64 `json:"usage"`
						Stats struct {
							Anon int64 `json:"anon"`
							RSS  int64 `json:"rss"`
						} `json:"stats"`
					} `json:"memory_stats"`
				}
				if json.NewDecoder(resp.Body).Decode(&st) == nil {
					rss := st.MemoryStats.Stats.Anon
					if rss == 0 {
						rss = st.MemoryStats.Stats.RSS
					}
					if rss == 0 {
						rss = st.MemoryStats.Usage
					}
					record(rss)
				}
				_ = resp.Body.Close()
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "docker", "exec", container, "sh", "-c",
			`awk '/VmHWM:/{s+=$2} END{print s+0}' /proc/[0-9]*/status 2>/dev/null`).Output()
		if err != nil {
			return
		}
		if v, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil && v > 0 {
			record(v * 1024)
		}
	}
	sample()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			sample()
			return
		case <-ticker.C:
			sample()
		}
	}
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := slices.Clone(vals)
	slices.Sort(cp)
	idx := int(math.Ceil(p*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return math.Round(cp[idx]*100) / 100
}

func parseConcurrencyCSV(csv string) ([]int, error) {
	parts := strings.Split(csv, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("invalid concurrency value %q", p)
		}
		out = append(out, n)
	}
	return out, nil
}

func describeHardware() string {
	out, err := exec.Command("uname", "-srm").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out)) + " (Docker 2 vCPU / 512MiB container cap)"
}

func writeReportFiles(outDir string, report benchmarkReport) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	ts := time.Now().UTC().Format("20060102-150405")
	jsonBytes, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "benchmark-"+ts+".json"), jsonBytes, 0o644); err != nil {
		return err
	}

	var md strings.Builder
	fmt.Fprintf(&md, "# 同机确定性对照压测报告\n\n")
	fmt.Fprintf(&md, "- **生成时间**：`%s`\n", report.GeneratedAt)
	fmt.Fprintf(&md, "- **运行环境**：`%s`\n", report.Hardware)
	fmt.Fprintf(&md, "- **Mock 上游固定 TTFT**：`%.0f ms`\n\n", report.MockTTFTMs)
	fmt.Fprintf(&md, "## 1. Chat Completions 阶梯并发对照（Go 网关 vs FastAPI 基线）\n\n")
	fmt.Fprintf(&md, "| 并发数 | Go 附加 P95 (ms) | Go 附加 P99 (ms) | Go Peak RSS (MiB) | Go 成功/总数 | FastAPI 附加 P95 (ms) | FastAPI 附加 P99 (ms) | FastAPI Peak RSS (MiB) | FastAPI 成功/总数 |\n")
	fmt.Fprintf(&md, "| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, row := range report.Ladder {
		pyP95, pyP99, pyRSS, pyOK := "-", "-", "-", "-"
		if row.FastAPI != nil {
			pyP95 = fmt.Sprintf("%.2f", row.FastAPI.P95AddedMs)
			pyP99 = fmt.Sprintf("%.2f", row.FastAPI.P99AddedMs)
			pyRSS = fmt.Sprintf("%.1f", row.FastAPI.PeakRSSMiB)
			pyOK = fmt.Sprintf("%d/%d", row.FastAPI.SuccessCount, row.FastAPI.TotalRequests)
		}
		fmt.Fprintf(&md, "| %d | %.2f | %.2f | %.1f | %d/%d | %s | %s | %s | %s |\n",
			row.Concurrency, row.Go.P95AddedMs, row.Go.P99AddedMs, row.Go.PeakRSSMiB,
			row.Go.SuccessCount, row.Go.TotalRequests, pyP95, pyP99, pyRSS, pyOK)
	}
	fmt.Fprintf(&md, "\n## 2. Responses API 原生透传与跨协议翻译\n\n")
	fmt.Fprintf(&md, "| 并发数 | 模式 | Go 附加 P95 (ms) | Go 附加 P99 (ms) | Go Peak RSS (MiB) | FastAPI 附加 P95 (ms) | FastAPI 附加 P99 (ms) |\n")
	fmt.Fprintf(&md, "| :--- | :--- | ---: | ---: | ---: | ---: | ---: |\n")
	for _, row := range report.DualProto {
		pyP95, pyP99 := "-", "-"
		if row.FastAPI != nil {
			pyP95 = fmt.Sprintf("%.2f", row.FastAPI.P95AddedMs)
			pyP99 = fmt.Sprintf("%.2f", row.FastAPI.P99AddedMs)
		}
		fmt.Fprintf(&md, "| %d | `%s` | %.2f | %.2f | %.1f | %s | %s |\n",
			row.Concurrency, row.Mode, row.Go.P95AddedMs, row.Go.P99AddedMs, row.Go.PeakRSSMiB, pyP95, pyP99)
	}
	fmt.Fprintf(&md, "\n## 3. 断连 Goroutine 归零与 Lua 租约过期回收验证\n\n")
	fmt.Fprintf(&md, "- **强断并发流数**：`%d`\n", report.LeakCheck.DisconnectStreams)
	fmt.Fprintf(&md, "- **基线 Goroutine → 断连恢复后 Goroutine**：`%d -> %d`（`goroutine_zeroed=%v`）\n",
		report.LeakCheck.BaselineGoroutines, report.LeakCheck.PostDisconnectGoroutines, report.LeakCheck.GoroutineZeroed)
	fmt.Fprintf(&md, "- **断连后 `gateway_active_sse_streams`**：`%d`\n", report.LeakCheck.ActiveSSEStreamsAfter)
	fmt.Fprintf(&md, "- **注入未结算过期租约数 → `/metrics` 清扫增量**：`%d -> %.0f`（`quota_recovery_accurate=%v`）\n",
		report.LeakCheck.InjectedExpiredLeases, report.LeakCheck.MetricsSweptDelta, report.LeakCheck.QuotaRecoveryAccurate)

	mdStr := md.String()
	if err := os.WriteFile(filepath.Join(outDir, "benchmark-"+ts+".md"), []byte(mdStr), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "latest-report.md"), []byte(mdStr), 0o644); err != nil {
		return err
	}
	fmt.Printf("\n%s\n", mdStr)
	return nil
}
