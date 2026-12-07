package archcheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/nsxzhou/go-ai-gateway/internal/admission"
	"github.com/nsxzhou/go-ai-gateway/internal/config"
	"github.com/nsxzhou/go-ai-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-gateway/internal/relay"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	// Package lives at <repo>/backend/internal/archcheck.
	root := filepath.Clean(filepath.Join(wd, "..", "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "Makefile")); err != nil {
		t.Fatalf("failed to resolve repo root from %s: %v", wd, err)
	}
	return root
}

func TestPackageDependencyBoundaries(t *testing.T) {
	root := repoRoot(t)
	const modPrefix = "github.com/nsxzhou/go-ai-gateway/"

	// 1. fasthttp must never appear in any go.mod or .go import across backend/ or bench/.
	for _, modFile := range []string{"backend/go.mod", "bench/go.mod"} {
		data, err := os.ReadFile(filepath.Join(root, modFile))
		if err != nil {
			t.Fatalf("read %s: %v", modFile, err)
		}
		if strings.Contains(string(data), "fasthttp") {
			t.Fatalf("%s must never depend on fasthttp", modFile)
		}
	}

	fset := token.NewFileSet()
	for _, goRoot := range []string{"backend", "bench"} {
		err := filepath.WalkDir(filepath.Join(root, goRoot), func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "bin" || d.Name() == "dist" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			rel, _ := filepath.Rel(root, path)
			relSlash := filepath.ToSlash(rel)

			for _, imp := range f.Imports {
				pkgPath := strings.Trim(imp.Path.Value, `"`)
				if strings.Contains(pkgPath, "fasthttp") {
					t.Errorf("%s imports banned fasthttp package %q", relSlash, pkgPath)
				}
				if strings.HasPrefix(relSlash, "backend/internal/domain/") {
					firstSeg := strings.Split(pkgPath, "/")[0]
					if strings.Contains(firstSeg, ".") && pkgPath != "github.com/google/uuid" {
						t.Errorf("%s (domain) must not import external dependency %q", relSlash, pkgPath)
					}
					if strings.HasPrefix(pkgPath, modPrefix) {
						t.Errorf("%s (domain) must not import internal sibling %q", relSlash, pkgPath)
					}
				}
				if strings.HasPrefix(relSlash, "backend/internal/relay/") || strings.HasPrefix(relSlash, "backend/internal/server/") {
					if pkgPath == modPrefix+"internal/store" ||
						strings.HasPrefix(pkgPath, "github.com/jackc/pgx") ||
						strings.HasPrefix(pkgPath, "github.com/redis/go-redis") {
						t.Errorf("%s must stay decoupled from storage driver/store package %q", relSlash, pkgPath)
					}
				}
				if strings.HasPrefix(relSlash, "backend/internal/admission/") || strings.HasPrefix(relSlash, "backend/internal/ledger/") {
					if pkgPath == modPrefix+"internal/relay" || pkgPath == modPrefix+"internal/server" {
						t.Errorf("%s must not import upper layer %q", relSlash, pkgPath)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", goRoot, err)
		}
	}
}

func TestAdmissionSchemaTelemetryAndRelayInvariants(t *testing.T) {
	root := repoRoot(t)

	// 1. Admission defaults & bounded Redis Lua sweep invariants.
	if admission.MaxSweepPerReserve != 32 {
		t.Fatalf("expected MaxSweepPerReserve == 32, got %d", admission.MaxSweepPerReserve)
	}
	if def := config.Default().Admission.DefaultMaxOutputTokens; def != 4096 {
		t.Fatalf("expected DefaultMaxOutputTokens == 4096, got %d", def)
	}

	scriptsBytes, err := os.ReadFile(filepath.Join(root, "backend/internal/admission/scripts.go"))
	if err != nil {
		t.Fatalf("read scripts.go: %v", err)
	}
	scriptsSrc := string(scriptsBytes)
	for _, needle := range []string{"redis.call('TIME')", "'LIMIT', 0, 32"} {
		if !strings.Contains(scriptsSrc, needle) {
			t.Fatalf("admission/scripts.go missing required Lua invariant %q", needle)
		}
	}

	ctrlBytes, err := os.ReadFile(filepath.Join(root, "backend/internal/admission/controller.go"))
	if err != nil {
		t.Fatalf("read controller.go: %v", err)
	}
	if !strings.Contains(string(ctrlBytes), `{" + tenantID + "}`) {
		t.Fatalf("admission/controller.go must shard Redis keys via {tenant_id} hash tag")
	}

	// 2. Migrations schema: no billing USD column or prompt/completion body storage; nullable model_id/channel_id.
	sqlBytes, err := os.ReadFile(filepath.Join(root, "backend/migrations/00001_init.sql"))
	if err != nil {
		t.Fatalf("read 00001_init.sql: %v", err)
	}
	sqlSrc := strings.ToLower(string(sqlBytes))
	for _, forbidden := range []string{"cost_usd", "price_per_1m", "price_multiplier", "prompt_body", "completion_body"} {
		if strings.Contains(sqlSrc, forbidden) {
			t.Fatalf("00001_init.sql contains forbidden column %q", forbidden)
		}
	}
	if !strings.Contains(sqlSrc, "model_id        uuid references models(id)") ||
		!strings.Contains(sqlSrc, "channel_id      uuid references channels(id)") {
		t.Fatalf("ledger_entries.model_id and channel_id must remain nullable foreign keys")
	}

	// 3. Telemetry locked semconv v1.37.0/genaiconv and all 4 GenAI instruments.
	telBytes, err := os.ReadFile(filepath.Join(root, "backend/internal/telemetry/provider.go"))
	if err != nil {
		t.Fatalf("read telemetry/provider.go: %v", err)
	}
	telSrc := string(telBytes)
	for _, req := range []string{
		"go.opentelemetry.io/otel/semconv/v1.37.0/genaiconv",
		"genaiconv.NewServerTimeToFirstToken",
		"genaiconv.NewServerTimePerOutputToken",
		"genaiconv.NewClientTokenUsage",
		"genaiconv.NewClientOperationDuration",
	} {
		if !strings.Contains(telSrc, req) {
			t.Fatalf("telemetry/provider.go missing %q", req)
		}
	}

	// 4. Relay stateless Responses & Recovery ErrAbortHandler guards.
	parseBytes, err := os.ReadFile(filepath.Join(root, "backend/internal/relay/parse.go"))
	if err != nil {
		t.Fatalf("read relay/parse.go: %v", err)
	}
	parseSrc := string(parseBytes)
	for _, req := range []string{"previous_response_id", `"store"`, "include_usage"} {
		if !strings.Contains(parseSrc, req) {
			t.Fatalf("relay/parse.go missing stateless/usage invariant %q", req)
		}
	}

	mwBytes, err := os.ReadFile(filepath.Join(root, "backend/internal/server/middleware.go"))
	if err != nil {
		t.Fatalf("read server/middleware.go: %v", err)
	}
	mwSrc := string(mwBytes)
	if !strings.Contains(mwSrc, "http.ErrAbortHandler") || !strings.Contains(mwSrc, "c.Writer.Written()") {
		t.Fatalf("server/middleware.go RecoveryMiddleware must guard http.ErrAbortHandler and c.Writer.Written()")
	}

	// 5. Router enforces AdminAuthMiddleware + NonStreamTimeoutMiddleware on /admin/v1 and VirtualKeyAuthMiddleware on /v1.
	routerBytes, err := os.ReadFile(filepath.Join(root, "backend/internal/server/router.go"))
	if err != nil {
		t.Fatalf("read server/router.go: %v", err)
	}
	routerSrc := string(routerBytes)
	for _, req := range []string{
		"VirtualKeyAuthMiddleware(deps.Authenticator)",
		"NonStreamTimeoutMiddleware(deps.ServerConfig.NonStreamTimeout)",
		"AdminAuthMiddleware(deps.AdminSession",
	} {
		if !strings.Contains(routerSrc, req) {
			t.Fatalf("server/router.go missing auth/timeout guard %q", req)
		}
	}
}

type dtoField struct {
	JSONName string
	Nullable bool
}

func TestGoToTypeScriptAdminContract(t *testing.T) {
	root := repoRoot(t)
	goDTOs := parseGoDTOFields(t,
		filepath.Join(root, "backend/internal/admin/types.go"),
		filepath.Join(root, "backend/internal/store/admin_repo.go"),
	)
	tsInterfaces, tsUnions := parseTypeScriptContracts(t, filepath.Join(root, "frontend/src/api/types.ts"))

	mapping := map[string]string{
		"TenantDTO":               "Tenant",
		"VirtualKeyDTO":           "VirtualKey",
		"CreatedVirtualKeyDTO":    "CreatedVirtualKey",
		"ModelDTO":                     "Model",
		"ChannelDTO":                   "Channel",
		"RouteDTO":                     "Route",
		"UpstreamModelDTO":             "UpstreamModel",
		"UpstreamModelsResultDTO":      "UpstreamModelsResult",
		"ImportChannelModelsResultDTO": "ImportChannelModelsResult",
		"LedgerRowDTO":            "LedgerRow",
		"DashboardSummaryDTO":     "DashboardSummary",
		"DashboardSummaryMetrics": "DashboardSummaryMetrics",
		"DashboardSeriesPoint":  "DashboardSeriesPoint",
		"PaginationMeta":          "PaginationMeta",
		"ErrorDetail":             "ApiErrorDetail",
		"ErrorEnvelope":           "ApiErrorEnvelope",
	}

	for _, name := range rangeSortedKeys(goDTOs) {
		if strings.HasSuffix(name, "DTO") {
			if _, covered := mapping[name]; !covered {
				t.Errorf("exported Go DTO %s is not mapped in TestGoToTypeScriptAdminContract", name)
			}
		}
	}

	for goName, tsName := range mapping {
		gFields, ok := goDTOs[goName]
		if !ok {
			t.Fatalf("missing Go struct %s", goName)
		}
		tFields, ok := tsInterfaces[tsName]
		if !ok {
			t.Fatalf("missing TypeScript interface %s", tsName)
		}
		if len(gFields) != len(tFields) {
			t.Errorf("%s (%d fields) != TS %s (%d fields)", goName, len(gFields), tsName, len(tFields))
		}
		for name, gf := range gFields {
			tf, exists := tFields[name]
			if !exists {
				t.Errorf("Go %s.%s missing in TS %s", goName, name, tsName)
				continue
			}
			if gf.Nullable != tf.Nullable {
				t.Errorf("nullability mismatch for %s.%s (Go nullable=%v vs TS nullable=%v)", goName, name, gf.Nullable, tf.Nullable)
			}
		}
		for name := range tFields {
			if _, exists := gFields[name]; !exists {
				t.Errorf("TS %s.%s does not exist in Go %s", tsName, name, goName)
			}
		}
	}

	// Verify domain enums match TypeScript union literals.
	expectedEnums := map[string][]string{
		"TenantStatus":     {string(domain.TenantStatusActive), string(domain.TenantStatusDisabled)},
		"VirtualKeyStatus": {string(domain.VirtualKeyStatusActive), string(domain.VirtualKeyStatusDisabled), string(domain.VirtualKeyStatusRevoked)},
		"ProtocolMode":     {string(domain.ProtocolChatCompletionsOnly), string(domain.ProtocolResponsesOnly), string(domain.ProtocolDual)},
		"CircuitState":     {string(relay.CircuitClosed), string(relay.CircuitOpen), string(relay.CircuitHalfOpen)},
	}
	for enumName, vals := range expectedEnums {
		tsVals, ok := tsUnions[enumName]
		if !ok {
			t.Fatalf("missing TS union %s", enumName)
		}
		for _, v := range vals {
			if !tsVals[v] {
				t.Errorf("TS union %s missing Go value %q", enumName, v)
			}
		}
		if len(tsVals) != len(vals) {
			t.Errorf("TS union %s count %d != Go enum count %d", enumName, len(tsVals), len(vals))
		}
	}
}

func parseGoDTOFields(t *testing.T, paths ...string) map[string]map[string]dtoField {
	t.Helper()
	fset := token.NewFileSet()
	rawStructs := make(map[string]*ast.StructType)
	for _, p := range paths {
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", p, err)
		}
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if st, ok := ts.Type.(*ast.StructType); ok {
					rawStructs[ts.Name.Name] = st
				}
			}
		}
	}

	resolved := make(map[string]map[string]dtoField)
	var resolve func(name string) map[string]dtoField
	resolve = func(name string) map[string]dtoField {
		if out, ok := resolved[name]; ok {
			return out
		}
		st, ok := rawStructs[name]
		if !ok {
			return nil
		}
		out := make(map[string]dtoField)
		if st.Fields != nil {
			for _, fld := range st.Fields.List {
				if len(fld.Names) == 0 {
					// Embedded struct (e.g., VirtualKeyDTO inside CreatedVirtualKeyDTO)
					if id, ok := fld.Type.(*ast.Ident); ok {
						for k, v := range resolve(id.Name) {
							out[k] = v
						}
					}
					continue
				}
				if fld.Tag == nil {
					continue
				}
				tagVal := strings.Trim(fld.Tag.Value, "`")
				jsonTag := extractStructTag(tagVal, "json")
				if jsonTag == "" || jsonTag == "-" {
					continue
				}
				jsonName := strings.Split(jsonTag, ",")[0]
				_, isPtr := fld.Type.(*ast.StarExpr)
				out[jsonName] = dtoField{
					JSONName: jsonName,
					Nullable: isPtr,
				}
			}
		}
		resolved[name] = out
		return out
	}

	for name := range rawStructs {
		resolve(name)
	}
	return resolved
}

func rangeSortedKeys(m map[string]map[string]dtoField) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func extractStructTag(tag, key string) string {
	re := regexp.MustCompile(key + `:"([^"]*)"`)
	m := re.FindStringSubmatch(tag)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func parseTypeScriptContracts(t *testing.T, path string) (map[string]map[string]dtoField, map[string]map[string]bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(data)
	interfaces := make(map[string]map[string]dtoField)

	ifaceHeaderRe := regexp.MustCompile(`export interface (\w+)(?:<[^>]+>)?(?:\s+extends\s+(\w+))?\s*\{`)
	lines := strings.Split(src, "\n")
	var currentName string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := ifaceHeaderRe.FindStringSubmatch(trimmed); len(m) >= 2 {
			currentName = m[1]
			interfaces[currentName] = make(map[string]dtoField)
			if len(m) >= 3 && m[2] != "" {
				for k, v := range interfaces[m[2]] {
					interfaces[currentName][k] = v
				}
			}
			continue
		}
		if currentName != "" {
			if trimmed == "}" {
				currentName = ""
				continue
			}
			if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") {
				continue
			}
			parts := strings.SplitN(trimmed, ":", 2)
			if len(parts) != 2 {
				continue
			}
			fieldName := strings.TrimSuffix(strings.TrimSpace(parts[0]), "?")
			fieldType := strings.TrimSpace(parts[1])
			nullable := strings.Contains(fieldType, "| null") || strings.Contains(fieldType, "null |")
			interfaces[currentName][fieldName] = dtoField{
				JSONName: fieldName,
				Nullable: nullable,
			}
		}
	}

	unions := make(map[string]map[string]bool)
	unionRe := regexp.MustCompile(`export type (\w+)\s*=\s*([^;]+);`)
	litRe := regexp.MustCompile(`"([^"]+)"`)
	for _, m := range unionRe.FindAllStringSubmatch(src, -1) {
		set := make(map[string]bool)
		for _, lm := range litRe.FindAllStringSubmatch(m[2], -1) {
			set[lm[1]] = true
		}
		if len(set) > 0 {
			unions[m[1]] = set
		}
	}
	return interfaces, unions
}

func TestDeployNginxMatchesGatewayConfig(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "deploy/nginx.conf"))
	if err != nil {
		t.Fatalf("read deploy/nginx.conf: %v", err)
	}
	conf := string(data)

	reMaxBody := regexp.MustCompile(`client_max_body_size\s+(\d+)([kmgKMG]?);`)
	m := reMaxBody.FindStringSubmatch(conf)
	if len(m) < 2 {
		t.Fatalf("deploy/nginx.conf missing client_max_body_size")
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		t.Fatalf("parse client_max_body_size: %v", err)
	}
	mult := int64(1)
	switch strings.ToLower(m[2]) {
	case "k":
		mult = 1 << 10
	case "m":
		mult = 1 << 20
	case "g":
		mult = 1 << 30
	}
	nginxBytes := n * mult
	gatewayBytes := config.Default().Relay.MaxRequestBodyBytes
	if nginxBytes <= gatewayBytes {
		t.Fatalf("nginx client_max_body_size (%d) must exceed gateway MaxRequestBodyBytes (%d)", nginxBytes, gatewayBytes)
	}

	v1BlockRe := regexp.MustCompile(`(?s)location\s+\^~\s+/v1/\s*\{(.*?)\}`)
	v1Match := v1BlockRe.FindStringSubmatch(conf)
	if len(v1Match) < 2 || !strings.Contains(v1Match[1], "proxy_buffering off;") || !strings.Contains(v1Match[1], "proxy_cache off;") {
		t.Fatalf("nginx /v1/ block must disable proxy_buffering and proxy_cache")
	}

	for _, blocked := range []string{`location = /metrics`, `location ^~ /debug/`} {
		idx := strings.Index(conf, blocked)
		if idx < 0 || !strings.Contains(conf[idx:min(len(conf), idx+80)], "return 404;") {
			t.Fatalf("nginx must block %s with return 404;", blocked)
		}
	}
}

func TestSurvivingDocsHaveValidLinks(t *testing.T) {
	root := repoRoot(t)
	makeData, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	makeSrc := string(makeData)

	linkRe := regexp.MustCompile(`\[[^\]]+\]\(([^)#?\s]+)(?:#[^)\s]+)?\)`)
	makeTargetRe := regexp.MustCompile("`make ([a-zA-Z0-9_-]+)`")

	var docs []string
	for _, candidate := range []string{"README.md", "AGENTS.md", "bench/README.md", "GLOSSARY.md"} {
		full := filepath.Join(root, candidate)
		if _, err := os.Stat(full); err == nil {
			docs = append(docs, full)
		}
	}
	adrNumRe := regexp.MustCompile(`^(\d{4})-[a-z0-9-]+\.md$`)
	seenADRs := make(map[string]string)
	for _, sub := range []string{"docs"} {
		subDir := filepath.Join(root, sub)
		if _, err := os.Stat(subDir); err == nil {
			_ = filepath.WalkDir(subDir, func(path string, d fs.DirEntry, walkErr error) error {
				if walkErr == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
					docs = append(docs, path)
					rel, _ := filepath.Rel(root, path)
					if strings.HasPrefix(filepath.ToSlash(rel), "docs/adr/") {
						m := adrNumRe.FindStringSubmatch(d.Name())
						if len(m) != 2 {
							t.Errorf("%s does not match ADR filename format NNNN-slug.md", filepath.ToSlash(rel))
						} else if prev, dup := seenADRs[m[1]]; dup {
							t.Errorf("duplicate ADR number %s in %s and %s", m[1], prev, filepath.ToSlash(rel))
						} else {
							seenADRs[m[1]] = filepath.ToSlash(rel)
						}
					}
				}
				return nil
			})
		}
	}

	for _, doc := range docs {
		raw, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("read %s: %v", doc, err)
		}
		text := string(raw)
		dir := filepath.Dir(doc)
		for _, m := range linkRe.FindAllStringSubmatch(text, -1) {
			target := m[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			resolved := filepath.Clean(filepath.Join(dir, target))
			if _, err := os.Stat(resolved); err != nil {
				relDoc, _ := filepath.Rel(root, doc)
				t.Errorf("%s contains broken relative link %q (resolved %s)", relDoc, target, resolved)
			}
		}
		for _, m := range makeTargetRe.FindAllStringSubmatch(text, -1) {
			target := m[1]
			if !strings.Contains(makeSrc, target+":") {
				relDoc, _ := filepath.Rel(root, doc)
				t.Errorf("%s references unknown make target %q", relDoc, target)
			}
		}
	}
}

func TestGlossaryMatchesGwlint(t *testing.T) {
	root := repoRoot(t)
	glossaryPath := filepath.Join(root, "GLOSSARY.md")
	glossaryRaw, err := os.ReadFile(glossaryPath)
	if err != nil {
		if os.IsNotExist(err) {
			t.Skip("GLOSSARY.md not present")
		}
		t.Fatalf("read GLOSSARY.md: %v", err)
	}

	glossaryTerms := make(map[string]string)
	avoidLineRe := regexp.MustCompile(`^\s*_Avoid_\s*:\s*(.+?)\s*$`)
	for _, line := range strings.Split(string(glossaryRaw), "\n") {
		m := avoidLineRe.FindStringSubmatch(line)
		if len(m) != 2 {
			continue
		}
		for _, item := range strings.Split(m[1], ",") {
			rawTerm := strings.TrimSpace(item)
			if rawTerm == "" {
				continue
			}
			norm := normalizeGlossaryTerm(rawTerm)
			if norm != "" {
				glossaryTerms[norm] = rawTerm
			}
		}
	}
	if len(glossaryTerms) == 0 {
		t.Fatalf("expected at least one _Avoid_ term in GLOSSARY.md")
	}

	gwlintPath := filepath.Join(root, "backend/cmd/gwlint/main.go")
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, gwlintPath, nil, 0)
	if err != nil {
		t.Fatalf("parse gwlint/main.go: %v", err)
	}

	gwSingle := make(map[string]bool)
	gwCompound := make(map[string]bool)
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				switch name.Name {
				case "avoidSingleTokens":
					cl, ok := vs.Values[i].(*ast.CompositeLit)
					if !ok {
						t.Fatalf("gwlint avoidSingleTokens is not a CompositeLit")
					}
					for _, elt := range cl.Elts {
						kv, ok := elt.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						lit, ok := kv.Key.(*ast.BasicLit)
						if !ok {
							continue
						}
						key, err := strconv.Unquote(lit.Value)
						if err == nil && key != "" {
							gwSingle[strings.ToLower(key)] = true
						}
					}
				case "avoidCompoundPattern":
					call, ok := vs.Values[i].(*ast.CallExpr)
					if !ok || len(call.Args) != 1 {
						t.Fatalf("gwlint avoidCompoundPattern is not a single-arg regexp call")
					}
					lit, ok := call.Args[0].(*ast.BasicLit)
					if !ok {
						t.Fatalf("gwlint avoidCompoundPattern arg is not a BasicLit")
					}
					pattern, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatalf("unquote avoidCompoundPattern: %v", err)
					}
					inner := strings.TrimPrefix(pattern, `(?i)\b(`)
					inner = strings.TrimSuffix(inner, `)s?\b`)
					for _, part := range strings.Split(inner, "|") {
						norm := normalizeGlossaryTerm(strings.ReplaceAll(part, `[_\s-]?`, "_"))
						if norm != "" {
							gwCompound[norm] = true
						}
					}
				}
			}
		}
	}

	if len(gwSingle) == 0 || len(gwCompound) == 0 {
		t.Fatalf("failed to parse gwlint avoid patterns (single=%d, compound=%d)", len(gwSingle), len(gwCompound))
	}

	for norm, rawTerm := range glossaryTerms {
		if !gwSingle[norm] && !gwCompound[norm] {
			t.Errorf("GLOSSARY.md _Avoid_ term %q (normalized %q) is not enforced in backend/cmd/gwlint/main.go", rawTerm, norm)
		}
	}

	for tok := range gwSingle {
		if _, ok := glossaryTerms[tok]; ok {
			continue
		}
		if strings.HasSuffix(tok, "s") {
			if _, ok := glossaryTerms[strings.TrimSuffix(tok, "s")]; ok {
				continue
			}
		}
		t.Errorf("gwlint avoidSingleTokens entry %q has no matching _Avoid_ term in GLOSSARY.md", tok)
	}
	for tok := range gwCompound {
		if _, ok := glossaryTerms[tok]; !ok {
			t.Errorf("gwlint avoidCompoundPattern entry %q has no matching _Avoid_ term in GLOSSARY.md", tok)
		}
	}
}

func normalizeGlossaryTerm(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	for strings.Contains(s, "__") {
		s = strings.ReplaceAll(s, "__", "_")
	}
	return strings.Trim(s, "_")
}
