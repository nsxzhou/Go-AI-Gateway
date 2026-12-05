package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Violation describes a static invariant failure detected by gwlint.
type Violation struct {
	Pos     token.Position
	Rule    string
	Message string
}

func (v Violation) String() string {
	return fmt.Sprintf("%s: [%s] %s", v.Pos.String(), v.Rule, v.Message)
}

var (
	domainGlossaryPkgs = map[string]bool{
		"domain":    true,
		"admin":     true,
		"store":     true,
		"admission": true,
		"ledger":    true,
	}

	avoidSingleTokens = map[string]string{
		"account":        "Tenant / Admin User",
		"accounts":       "Tenant / Admin User",
		"organization":   "Tenant",
		"organizations":  "Tenant",
		"project":        "Tenant",
		"projects":       "Tenant",
		"balance":        "Quota",
		"balances":       "Quota",
		"credit":         "Quota",
		"credits":        "Quota",
		"allowance":      "Quota",
		"allowances":     "Quota",
		"deployment":     "Model",
		"deployments":    "Model",
		"operator":       "Admin User",
		"operators":      "Admin User",
		"superuser":      "Admin User",
		"superusers":     "Admin User",
		"staff":          "Admin User",
		"reconciliation": "Settlement",
	}

	avoidCompoundPattern = regexp.MustCompile(`(?i)\b(app[_\s-]?key|quota[_\s-]?lock|pre[_\s-]?deduction|post[_\s-]?deduction|audit[_\s-]?log|billing[_\s-]?record|usage[_\s-]?log)s?\b`)
	wordSplitRe          = regexp.MustCompile(`[A-Za-z][a-z0-9]*|[0-9]+`)
	commentWordRe        = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_-]*`)
	jsonTagRe            = regexp.MustCompile(`json:"([^",]+)`)

	sensitiveLogKeys = map[string]bool{
		"messages":        true,
		"input":           true,
		"prompt":          true,
		"prompt_body":     true,
		"completion":      true,
		"completion_body": true,
		"raw_body":        true,
		"request_body":    true,
		"response_body":   true,
		"api_key":         true,
		"secret_key":      true,
		"password":        true,
		"master_key":      true,
		"jwt_secret":      true,
	}

	sensitiveVarNames = map[string]bool{
		"rawbody":        true,
		"reqbody":        true,
		"respbody":       true,
		"apikey":         true,
		"secretkey":      true,
		"password":       true,
		"masterkey":      true,
		"jwtsecret":      true,
		"messages":       true,
		"promptbody":     true,
		"completionbody": true,
	}
)

func main() {
	flag.Parse()
	targets := flag.Args()
	if len(targets) == 0 {
		targets = []string{"./..."}
	}

	dirs, err := expandTargets(targets)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gwlint: %v\n", err)
		os.Exit(2)
	}

	var all []Violation
	for _, dir := range dirs {
		vs, err := checkDir(dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "gwlint: %v\n", err)
			os.Exit(2)
		}
		all = append(all, vs...)
	}

	if len(all) > 0 {
		for _, v := range all {
			fmt.Fprintln(os.Stderr, v.String())
		}
		os.Exit(1)
	}
}

func expandTargets(targets []string) ([]string, error) {
	seen := make(map[string]bool)
	var dirs []string

	for _, t := range targets {
		recursive := strings.HasSuffix(t, "/...") || t == "..."
		root := strings.TrimSuffix(t, "/...")
		if root == "..." || root == "" {
			root = "."
		}
		absRoot, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		if !recursive {
			if !seen[absRoot] {
				seen[absRoot] = true
				dirs = append(dirs, absRoot)
			}
			continue
		}
		err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if !d.IsDir() {
				return nil
			}
			base := d.Name()
			if base == ".git" || base == "node_modules" || base == "testdata" || base == "bin" || base == "dist" {
				return filepath.SkipDir
			}
			entries, err := os.ReadDir(path)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
					if !seen[path] {
						seen[path] = true
						dirs = append(dirs, path)
					}
					break
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	slices.Sort(dirs)
	return dirs, nil
}

func checkDir(dir string) ([]Violation, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var files []*ast.File
	var isTest []bool
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		f, err := parser.ParseFile(fset, full, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
		isTest = append(isTest, strings.HasSuffix(e.Name(), "_test.go"))
	}
	if len(files) == 0 {
		return nil, nil
	}

	pkgRel := filepath.ToSlash(dir)
	pkgBase := filepath.Base(dir)

	var vs []Violation
	vs = append(vs, checkResponseWriterUnwrap(fset, files)...)
	for i, f := range files {
		vs = append(vs, checkHTTPServerAndBaseContext(fset, f, isTest[i])...)
		if !isTest[i] {
			if strings.HasSuffix(pkgRel, "/internal/relay") {
				vs = append(vs, checkRelayHTTPClient(fset, f)...)
			}
			if strings.HasSuffix(pkgRel, "/internal/relay") || strings.HasSuffix(pkgRel, "/internal/telemetry") {
				vs = append(vs, checkOTelUnits(fset, f)...)
			}
			vs = append(vs, checkSlogPrivacy(fset, f)...)
			vs = append(vs, checkBoundedBodyRead(fset, f)...)
			vs = append(vs, checkHandlerHTTPClient(fset, f)...)
			if domainGlossaryPkgs[pkgBase] && strings.Contains(pkgRel, "/internal/") {
				vs = append(vs, checkGlossaryTerms(fset, f)...)
			}
		}
	}
	return vs, nil
}

func checkHTTPServerAndBaseContext(fset *token.FileSet, f *ast.File, isTest bool) []Violation {
	var vs []Violation
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isSelectorNamed(lit.Type, "http", "Server") {
			return true
		}
		var hasReadHeaderTimeout bool
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "WriteTimeout":
				if !isZeroExpr(kv.Value) {
					vs = append(vs, Violation{
						Pos:     fset.Position(kv.Pos()),
						Rule:    "http-server-no-write-timeout",
						Message: "do not set http.Server.WriteTimeout; isolate non-streaming routes with NonStreamTimeoutMiddleware and SSE streams via ResponseController",
					})
				}
			case "ReadHeaderTimeout":
				hasReadHeaderTimeout = true
			case "BaseContext":
				if containsSignalNotifyContext(kv.Value) {
					vs = append(vs, Violation{
						Pos:     fset.Position(kv.Pos()),
						Rule:    "http-server-no-signal-basecontext",
						Message: "do not wire signal.NotifyContext directly into http.Server.BaseContext; inject a dedicated read-only drainCh instead",
					})
				}
			}
		}
		if !isTest && !hasReadHeaderTimeout {
			vs = append(vs, Violation{
				Pos:     fset.Position(lit.Pos()),
				Rule:    "http-server-read-header-timeout",
				Message: "production http.Server must explicitly set ReadHeaderTimeout",
			})
		}
		return true
	})

	// Also catch post-construction srv.WriteTimeout = ... in non-test code.
	if !isTest {
		ast.Inspect(f, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for i, lhs := range assign.Lhs {
				sel, ok := lhs.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "WriteTimeout" {
					continue
				}
				if i < len(assign.Rhs) && !isZeroExpr(assign.Rhs[i]) {
					vs = append(vs, Violation{
						Pos:     fset.Position(assign.Pos()),
						Rule:    "http-server-no-write-timeout",
						Message: "do not assign non-zero WriteTimeout on http.Server",
					})
				}
			}
			return true
		})
	}
	return vs
}

func checkResponseWriterUnwrap(fset *token.FileSet, files []*ast.File) []Violation {
	type rwWrapper struct {
		pos token.Pos
	}
	wrappers := make(map[string]rwWrapper)
	hasWriteMethod := make(map[string]bool)
	hasUnwrapMethod := make(map[string]bool)

	for _, f := range files {
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok || st.Fields == nil {
						continue
					}
					for _, fld := range st.Fields.List {
						if isResponseWriterType(fld.Type) {
							wrappers[ts.Name.Name] = rwWrapper{pos: ts.Pos()}
							break
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil || len(d.Recv.List) == 0 {
					continue
				}
				recvName := receiverTypeName(d.Recv.List[0].Type)
				if recvName == "" {
					continue
				}
				switch d.Name.Name {
				case "Write", "WriteHeader", "WriteString":
					hasWriteMethod[recvName] = true
				case "Unwrap":
					if d.Type.Params != nil && len(d.Type.Params.List) == 0 &&
						d.Type.Results != nil && len(d.Type.Results.List) == 1 &&
						isSelectorNamed(d.Type.Results.List[0].Type, "http", "ResponseWriter") {
						hasUnwrapMethod[recvName] = true
					}
				}
			}
		}
	}

	var vs []Violation
	for name, info := range wrappers {
		if hasWriteMethod[name] && !hasUnwrapMethod[name] {
			vs = append(vs, Violation{
				Pos:     fset.Position(info.pos),
				Rule:    "response-writer-unwrap",
				Message: fmt.Sprintf("type %s wraps ResponseWriter and overrides Write/WriteHeader without Unwrap() http.ResponseWriter", name),
			})
		}
	}
	return vs
}

func checkRelayHTTPClient(fset *token.FileSet, f *ast.File) []Violation {
	var vs []Violation
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isSelectorNamed(lit.Type, "http", "Client") {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Timeout" && !isZeroExpr(kv.Value) {
				vs = append(vs, Violation{
					Pos:     fset.Position(kv.Pos()),
					Rule:    "relay-no-global-http-client-timeout",
					Message: "relay http.Client must not set global Timeout; use FirstByteTimeout/IdleTimeout or request-scoped non-stream context",
				})
			}
		}
		return true
	})

	// Detect returning *http.Response with a function-scoped context.WithTimeout + defer cancel() attached to Do().
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || !returnsHTTPResponse(fn.Type) {
			continue
		}
		timeoutCtxVars := make(map[string]bool)
		deferredCancels := make(map[string]bool)
		var cancelNames []string
		for _, stmt := range fn.Body.List {
			if assign, ok := stmt.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 && len(assign.Lhs) == 2 {
				if isContextWithTimeoutCall(assign.Rhs[0]) {
					if cIdent, ok := assign.Lhs[0].(*ast.Ident); ok {
						if fIdent, ok := assign.Lhs[1].(*ast.Ident); ok {
							timeoutCtxVars[cIdent.Name] = true
							cancelNames = append(cancelNames, fIdent.Name)
						}
					}
				}
			}
			if def, ok := stmt.(*ast.DeferStmt); ok {
				if id, ok := def.Call.Fun.(*ast.Ident); ok && slices.Contains(cancelNames, id.Name) {
					deferredCancels[id.Name] = true
				}
			}
		}
		if len(deferredCancels) == 0 {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Clone" && sel.Sel.Name != "WithContext") {
				return true
			}
			if len(call.Args) == 1 {
				if id, ok := call.Args[0].(*ast.Ident); ok && timeoutCtxVars[id.Name] {
					vs = append(vs, Violation{
						Pos:     fset.Position(call.Pos()),
						Rule:    "relay-no-defer-cancel-on-response-stream",
						Message: "do not defer cancel() of context.WithTimeout in a function returning *http.Response; it prematurely cancels resp.Body",
					})
				}
			}
			return true
		})
	}
	return vs
}

func checkSlogPrivacy(fset *token.FileSet, f *ast.File) []Violation {
	var vs []Violation
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		method := sel.Sel.Name
		if !isSlogCall(sel.X, method) {
			return true
		}
		for i, arg := range call.Args {
			// Check direct string key/value pairs in logger.Info("msg", "key", val)
			if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				key := strings.Trim(lit.Value, "\"`")
				if sensitiveLogKeys[strings.ToLower(key)] && i > 0 {
					vs = append(vs, Violation{
						Pos:     fset.Position(lit.Pos()),
						Rule:    "slog-privacy",
						Message: fmt.Sprintf("do not log sensitive field %q via slog", key),
					})
				}
			}
			// Check slog.String("key", val) / slog.Any("key", val)
			if sub, ok := arg.(*ast.CallExpr); ok && isSlogAttrCall(sub) && len(sub.Args) >= 2 {
				if lit, ok := sub.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					key := strings.Trim(lit.Value, "\"`")
					if sensitiveLogKeys[strings.ToLower(key)] {
						vs = append(vs, Violation{
							Pos:     fset.Position(sub.Pos()),
							Rule:    "slog-privacy",
							Message: fmt.Sprintf("do not log sensitive attribute %q via slog", key),
						})
					}
				}
				if name := sensitiveIdentName(sub.Args[1]); name != "" {
					vs = append(vs, Violation{
						Pos:     fset.Position(sub.Args[1].Pos()),
						Rule:    "slog-privacy",
						Message: fmt.Sprintf("do not pass raw sensitive identifier %q to slog", name),
					})
				}
			}
			if name := sensitiveIdentName(arg); name != "" {
				vs = append(vs, Violation{
					Pos:     fset.Position(arg.Pos()),
					Rule:    "slog-privacy",
					Message: fmt.Sprintf("do not pass raw sensitive identifier %q to slog", name),
				})
			}
		}
		return true
	})
	return vs
}

func checkOTelUnits(fset *token.FileSet, f *ast.File) []Violation {
	var vs []Violation
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "RecordStreamFirstToken", "RecordStreamITL", "RecordUpstreamAttempt":
			for _, arg := range call.Args {
				if hasMillisecondExpr(arg) {
					vs = append(vs, Violation{
						Pos:     fset.Position(arg.Pos()),
						Rule:    "otel-seconds-unit",
						Message: fmt.Sprintf("%s must receive seconds (float64), not milliseconds", sel.Sel.Name),
					})
				}
			}
		}
		return true
	})
	return vs
}

func checkGlossaryTerms(fset *token.FileSet, f *ast.File) []Violation {
	var vs []Violation
	// 1. Exported declarations, struct fields, and JSON tags.
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name.IsExported() {
				if hit, repl := matchAvoidIdentifier(d.Name.Name); hit != "" {
					vs = append(vs, Violation{
						Pos:     fset.Position(d.Name.Pos()),
						Rule:    "glossary-term",
						Message: fmt.Sprintf("avoid %q in exported symbol %q (use %s)", hit, d.Name.Name, repl),
					})
				}
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name.IsExported() {
						if hit, repl := matchAvoidIdentifier(s.Name.Name); hit != "" {
							vs = append(vs, Violation{
								Pos:     fset.Position(s.Name.Pos()),
								Rule:    "glossary-term",
								Message: fmt.Sprintf("avoid %q in exported type %q (use %s)", hit, s.Name.Name, repl),
							})
						}
					}
					if st, ok := s.Type.(*ast.StructType); ok && st.Fields != nil {
						for _, fld := range st.Fields.List {
							for _, fn := range fld.Names {
								if hit, repl := matchAvoidIdentifier(fn.Name); hit != "" {
									vs = append(vs, Violation{
										Pos:     fset.Position(fn.Pos()),
										Rule:    "glossary-term",
										Message: fmt.Sprintf("avoid %q in struct field %q (use %s)", hit, fn.Name, repl),
									})
								}
							}
							if fld.Tag != nil {
								if m := jsonTagRe.FindStringSubmatch(fld.Tag.Value); len(m) == 2 && m[1] != "-" {
									if hit, repl := matchAvoidIdentifier(m[1]); hit != "" {
										vs = append(vs, Violation{
											Pos:     fset.Position(fld.Tag.Pos()),
											Rule:    "glossary-term",
											Message: fmt.Sprintf("avoid %q in json tag %q (use %s)", hit, m[1], repl),
										})
									}
								}
							}
						}
					}
				case *ast.ValueSpec:
					for _, nm := range s.Names {
						if nm.IsExported() {
							if hit, repl := matchAvoidIdentifier(nm.Name); hit != "" {
								vs = append(vs, Violation{
									Pos:     fset.Position(nm.Pos()),
									Rule:    "glossary-term",
									Message: fmt.Sprintf("avoid %q in exported value %q (use %s)", hit, nm.Name, repl),
								})
							}
						}
					}
				}
			}
		}
	}

	// 2. Comments inside domain/admin/store/admission/ledger packages.
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if hit, repl := matchAvoidComment(c.Text); hit != "" {
				vs = append(vs, Violation{
					Pos:     fset.Position(c.Pos()),
					Rule:    "glossary-term",
					Message: fmt.Sprintf("avoid %q in comment (use %s)", hit, repl),
				})
			}
		}
	}
	return vs
}

func matchAvoidIdentifier(ident string) (string, string) {
	if avoidCompoundPattern.MatchString(ident) {
		m := avoidCompoundPattern.FindString(ident)
		return m, "canonical domain term"
	}
	parts := strings.Split(ident, "_")
	for _, p := range parts {
		for _, tok := range wordSplitRe.FindAllString(p, -1) {
			low := strings.ToLower(tok)
			if repl, ok := avoidSingleTokens[low]; ok {
				return tok, repl
			}
		}
	}
	return "", ""
}

func matchAvoidComment(text string) (string, string) {
	if avoidCompoundPattern.MatchString(text) {
		return avoidCompoundPattern.FindString(text), "canonical domain term"
	}
	for _, w := range commentWordRe.FindAllString(text, -1) {
		low := strings.ToLower(w)
		if repl, ok := avoidSingleTokens[low]; ok {
			return w, repl
		}
	}
	return "", ""
}

func checkBoundedBodyRead(fset *token.FileSet, f *ast.File) []Violation {
	var vs []Violation
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !isSelectorNamed(call.Fun, "io", "ReadAll") || len(call.Args) != 1 {
			return true
		}
		if sel, ok := call.Args[0].(*ast.SelectorExpr); ok && sel.Sel.Name == "Body" {
			vs = append(vs, Violation{
				Pos:     fset.Position(call.Pos()),
				Rule:    "bounded-body-read",
				Message: "io.ReadAll on HTTP Body must be wrapped in io.LimitReader to prevent unbounded memory growth",
			})
		}
		return true
	})
	return vs
}

func checkHandlerHTTPClient(fset *token.FileSet, f *ast.File) []Violation {
	var vs []Violation
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || !isHTTPHandlerFunc(fn.Type) {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if ok && isSelectorNamed(lit.Type, "http", "Client") {
				vs = append(vs, Violation{
					Pos:     fset.Position(lit.Pos()),
					Rule:    "no-per-request-http-client",
					Message: "do not allocate a fresh http.Client inside an HTTP handler; share a package/service client with bounded Transport",
				})
			}
			return true
		})
	}
	return vs
}

func isHTTPHandlerFunc(ft *ast.FuncType) bool {
	if ft.Params == nil {
		return false
	}
	for _, p := range ft.Params.List {
		switch t := p.Type.(type) {
		case *ast.StarExpr:
			if isSelectorNamed(t.X, "gin", "Context") {
				return true
			}
		case *ast.SelectorExpr:
			if isSelectorNamed(t, "http", "ResponseWriter") {
				return true
			}
		}
	}
	return false
}

func isSelectorNamed(expr ast.Expr, pkg, name string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg && sel.Sel.Name == name
}

func isZeroExpr(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "0"
}

func containsSignalNotifyContext(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && isSelectorNamed(call.Fun, "signal", "NotifyContext") {
			found = true
			return false
		}
		return true
	})
	return found
}

func isResponseWriterType(expr ast.Expr) bool {
	return isSelectorNamed(expr, "http", "ResponseWriter") || isSelectorNamed(expr, "gin", "ResponseWriter")
}

func receiverTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverTypeName(t.X)
	case *ast.Ident:
		return t.Name
	default:
		return ""
	}
}

func returnsHTTPResponse(ft *ast.FuncType) bool {
	if ft.Results == nil {
		return false
	}
	for _, r := range ft.Results.List {
		if star, ok := r.Type.(*ast.StarExpr); ok && isSelectorNamed(star.X, "http", "Response") {
			return true
		}
	}
	return false
}

func isContextWithTimeoutCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	return isSelectorNamed(call.Fun, "context", "WithTimeout")
}

func sensitiveIdentName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		if sensitiveVarNames[strings.ToLower(e.Name)] {
			return e.Name
		}
	case *ast.SelectorExpr:
		if sensitiveVarNames[strings.ToLower(e.Sel.Name)] {
			return e.Sel.Name
		}
	}
	return ""
}

func isSlogCall(recv ast.Expr, method string) bool {
	switch method {
	case "Info", "Warn", "Error", "Debug", "LogAttrs":
	default:
		return false
	}
	id, ok := recv.(*ast.Ident)
	if !ok {
		return false
	}
	low := strings.ToLower(id.Name)
	return low == "slog" || strings.Contains(low, "log")
}

func isSlogAttrCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "slog" && sel.Sel.Name != "LogAttrs"
}

func hasMillisecondExpr(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Milliseconds" {
				found = true
				return false
			}
		case *ast.Ident:
			if strings.HasSuffix(x.Name, "Ms") || strings.HasSuffix(x.Name, "Millis") {
				found = true
				return false
			}
		}
		return true
	})
	return found
}
