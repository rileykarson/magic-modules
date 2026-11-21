package gopatcher

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

type parsedVariantFile struct {
	filePath  string
	isTmpl    bool
	origBytes []byte
	codeBytes []byte
	tmpl      tmplInfo
	tfile     *token.File
	astFile   *ast.File
	regs      []regEntry
}

func (pf *parsedVariantFile) offset(pos token.Pos) int {
	return pf.tfile.Offset(pos)
}

func (pf *parsedVariantFile) exprCode(e ast.Expr) string {
	if e == nil {
		return ""
	}
	s := pf.offset(e.Pos())
	end := pf.offset(e.End())
	if s < 0 || end > len(pf.codeBytes) || s >= end {
		return ""
	}
	return strings.TrimSpace(string(pf.codeBytes[s:end]))
}

type funcSym struct {
	pf   *parsedVariantFile
	decl *ast.FuncDecl
}

type varSym struct {
	pf   *parsedVariantFile
	expr ast.Expr
}

type methodKey struct {
	recvType string
	name     string
}

type boundExpr struct {
	pf   *parsedVariantFile
	expr ast.Expr
}

type serviceVariantPkg struct {
	serviceName string
	files       []*parsedVariantFile
	funcs       map[string]funcSym
	methods     map[methodKey]funcSym
	vars        map[string]varSym
	// zeroArgResConstructors maps constructor func name (e.g. "ResourceComputeInstance")
	// to the canonical resource name it owns, preventing cloned schemas from traversing into it.
	zeroArgResConstructors map[string]string
}

type rawServiceFile struct {
	filePath   string
	isTmpl     bool
	origBytes  []byte
	tmpl       tmplInfo
	sameMask   bool
	betaParsed *parsedVariantFile
	gaParsed   *parsedVariantFile
}

func runParallel(n int, fn func(i int)) {
	if n <= 0 {
		return
	}
	if n == 1 {
		fn(0)
		return
	}
	workers := min(runtime.GOMAXPROCS(0), 20, n)
	var nextIdx atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(nextIdx.Add(1) - 1)
				if i >= n {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
}

// IndexServicesRoot indexes all service directories under servicesRoot and returns a deterministic
// map keyed by canonical ResourceName (including "google_<base>_iam" for handwritten IAM schemas).
func IndexServicesRoot(servicesRoot string) (map[string]*ResourceTarget, error) {
	entries, err := os.ReadDir(servicesRoot)
	if err != nil {
		return nil, fmt.Errorf("reading services root %s: %w", servicesRoot, err)
	}
	var svcNames []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			svcNames = append(svcNames, entry.Name())
		}
	}
	slices.Sort(svcNames)

	loadedFiles := make([][]*rawServiceFile, len(svcNames))
	loadErrs := make([]error, len(svcNames))
	runParallel(len(svcNames), func(i int) {
		loadedFiles[i], loadErrs[i] = loadServiceRawFiles(filepath.Join(servicesRoot, svcNames[i]))
	})

	type activeSvc struct {
		name  string
		files []*rawServiceFile
	}
	var active []activeSvc
	var allFiles []*rawServiceFile
	for i, name := range svcNames {
		if loadErrs[i] != nil {
			return nil, loadErrs[i]
		}
		if len(loadedFiles[i]) > 0 {
			active = append(active, activeSvc{name: name, files: loadedFiles[i]})
			allFiles = append(allFiles, loadedFiles[i]...)
		}
	}

	// Parse files largest-first (LPT) across the worker pool to eliminate large-service stragglers.
	slices.SortFunc(allFiles, func(a, b *rawServiceFile) int {
		return cmp.Or(cmp.Compare(len(b.origBytes), len(a.origBytes)), cmp.Compare(a.filePath, b.filePath))
	})
	if err := parseFilesParallel(allFiles); err != nil {
		return nil, err
	}

	svcTargets := make([][]*ResourceTarget, len(active))
	runParallel(len(active), func(i int) {
		svcTargets[i] = indexParsedService(active[i].name, active[i].files)
	})

	out := make(map[string]*ResourceTarget)
	for _, targets := range svcTargets {
		for _, rt := range targets {
			if existing, ok := out[rt.ResourceName]; ok {
				mergeResourceTargets(existing, rt)
			} else {
				out[rt.ResourceName] = rt
			}
		}
	}
	return out, nil
}

// IndexServiceDir indexes all handwritten SDKv2, Plugin Framework, and IAM resources in serviceDir.
func IndexServiceDir(serviceDir string) ([]*ResourceTarget, error) {
	cleanDir := filepath.Clean(serviceDir)
	rawFiles, err := loadServiceRawFiles(cleanDir)
	if err != nil || len(rawFiles) == 0 {
		return nil, err
	}
	if err := parseFilesParallel(rawFiles); err != nil {
		return nil, err
	}
	return indexParsedService(filepath.Base(cleanDir), rawFiles), nil
}

func parseFilesParallel(files []*rawServiceFile) error {
	errs := make([]error, len(files))
	runParallel(len(files), func(i int) { errs[i] = parseRawServiceFile(files[i]) })
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func loadServiceRawFiles(cleanDir string) ([]*rawServiceFile, error) {
	entries, err := os.ReadDir(cleanDir) // os.ReadDir returns entries sorted by filename
	if err != nil {
		return nil, fmt.Errorf("reading service dir %s: %w", cleanDir, err)
	}

	var candidates []*rawServiceFile
	anyReg := false
	for _, entry := range entries {
		if entry.IsDir() || shouldSkipServiceFile(entry.Name()) {
			continue
		}
		fullPath := filepath.Join(cleanDir, entry.Name())
		origBytes, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", fullPath, err)
		}
		if hasResourceRegistrationBytes(origBytes) {
			anyReg = true
		}
		if hasSchemaOrRegistryImport(origBytes) || hasResourceRegistrationBytes(origBytes) {
			candidates = append(candidates, &rawServiceFile{
				filePath:  fullPath,
				isTmpl:    strings.HasSuffix(entry.Name(), ".go.tmpl"),
				origBytes: origBytes,
			})
		}
	}
	if !anyReg {
		return nil, nil
	}
	return candidates, nil
}

func parseRawServiceFile(rf *rawServiceFile) error {
	if !rf.isTmpl {
		pf, err := parseVariantBuffer(rf.filePath, false, rf.origBytes, rf.origBytes, tmplInfo{})
		if err != nil {
			return fmt.Errorf("parsing %s: %w", rf.filePath, err)
		}
		rf.sameMask = true
		rf.betaParsed = pf
		rf.gaParsed = pf
		return nil
	}

	rf.tmpl = parseTemplateStructure(rf.origBytes)
	maskedBeta := renderMaskedGoTemplate(rf.origBytes, rf.tmpl, "beta")
	maskedGA := renderMaskedGoTemplate(rf.origBytes, rf.tmpl, "ga")
	rf.sameMask = bytes.Equal(maskedBeta, maskedGA)

	if len(bytes.TrimSpace(maskedBeta)) > 0 {
		pf, err := parseVariantBuffer(rf.filePath, true, rf.origBytes, maskedBeta, rf.tmpl)
		if err != nil {
			return fmt.Errorf("parsing template %s (version=beta): %w", rf.filePath, err)
		}
		rf.betaParsed = pf
	}
	if rf.sameMask {
		rf.gaParsed = rf.betaParsed
		return nil
	}
	if len(bytes.TrimSpace(maskedGA)) > 0 {
		pf, err := parseVariantBuffer(rf.filePath, true, rf.origBytes, maskedGA, rf.tmpl)
		if err != nil {
			return fmt.Errorf("parsing template %s (version=ga): %w", rf.filePath, err)
		}
		rf.gaParsed = pf
	}
	return nil
}

func parseVariantBuffer(filePath string, isTmpl bool, origBytes, codeBytes []byte, tmpl tmplInfo) (*parsedVariantFile, error) {
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, filePath, codeBytes, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	pf := &parsedVariantFile{
		filePath:  filePath,
		isTmpl:    isTmpl,
		origBytes: origBytes,
		codeBytes: codeBytes,
		tmpl:      tmpl,
		tfile:     fset.File(af.Pos()),
		astFile:   af,
	}
	pf.regs = extractInitRegistrations(pf)
	return pf, nil
}

func indexParsedService(serviceName string, rawFiles []*rawServiceFile) []*ResourceTarget {
	betaFiles := make([]*parsedVariantFile, 0, len(rawFiles))
	hasDiffGA := false
	for _, rf := range rawFiles {
		if rf.betaParsed != nil {
			betaFiles = append(betaFiles, rf.betaParsed)
		}
		if !rf.sameMask {
			hasDiffGA = true
		}
	}

	byName := make(map[string]*ResourceTarget)
	if len(betaFiles) > 0 {
		buildServiceVariantPkg(serviceName, betaFiles).indexVariantResources(byName)
	}
	if hasDiffGA {
		gaFiles := make([]*parsedVariantFile, 0, len(rawFiles))
		for _, rf := range rawFiles {
			if rf.gaParsed != nil {
				gaFiles = append(gaFiles, rf.gaParsed)
			}
		}
		if len(gaFiles) > 0 {
			buildServiceVariantPkg(serviceName, gaFiles).indexVariantResources(byName)
		}
	}

	names := slices.Sorted(maps.Keys(byName))
	result := make([]*ResourceTarget, 0, len(names))
	for _, name := range names {
		rt := byName[name]
		for _, list := range rt.Fields {
			slices.SortFunc(list, func(a, b *FieldTarget) int { return cmp.Compare(a.TargetID, b.TargetID) })
		}
		result = append(result, rt)
	}
	return result
}

func shouldSkipServiceFile(name string) bool {
	if strings.Contains(name, "_test.go") || strings.Contains(name, "_sweeper.go") {
		return true
	}
	for _, pfx := range []string{"data_source_", "ephemeral_", "action_", "list_"} {
		if strings.HasPrefix(name, pfx) {
			return true
		}
	}
	return !(strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".go.tmpl"))
}

func hasResourceRegistrationBytes(b []byte) bool {
	return bytes.Contains(b, []byte(".Register(")) &&
		(bytes.Contains(b, []byte("SchemaTypeResource")) ||
			bytes.Contains(b, []byte("SchemaTypeIAMResource")) ||
			bytes.Contains(b, []byte("FrameworkResource")))
}

func hasSchemaOrRegistryImport(b []byte) bool {
	return bytes.Contains(b, []byte("helper/schema")) ||
		bytes.Contains(b, []byte("terraform-plugin-framework")) ||
		bytes.Contains(b, []byte(`/registry"`)) ||
		bytes.Contains(b, []byte("tpgiamresource"))
}

func mergeResourceTargets(dst, src *ResourceTarget) {
	if dst.Fields == nil {
		dst.Fields = make(map[string][]*FieldTarget)
	}
	if !dst.HasResDescription && src.HasResDescription {
		dst.HasResDescription = src.HasResDescription
		dst.CurrentResDesc = src.CurrentResDesc
		dst.CanPatchResDesc = src.CanPatchResDesc
		dst.resPatchMeta = src.resPatchMeta
	}
	for path, list := range src.Fields {
		for _, ft := range list {
			appendUniqueFieldTarget(dst, path, ft)
		}
	}
}

func appendUniqueFieldTarget(rt *ResourceTarget, path string, ft *FieldTarget) {
	if rt.Fields == nil {
		rt.Fields = make(map[string][]*FieldTarget)
	}
	for _, existing := range rt.Fields[path] {
		if existing.TargetID == ft.TargetID {
			return
		}
	}
	rt.Fields[path] = append(rt.Fields[path], ft)
}

func buildServiceVariantPkg(serviceName string, files []*parsedVariantFile) *serviceVariantPkg {
	pkg := &serviceVariantPkg{
		serviceName:            serviceName,
		files:                  files,
		funcs:                  make(map[string]funcSym),
		methods:                make(map[methodKey]funcSym),
		vars:                   make(map[string]varSym),
		zeroArgResConstructors: make(map[string]string),
	}

	for _, pf := range files {
		for _, decl := range pf.astFile.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil || len(d.Recv.List) == 0 {
					if d.Name.Name != "init" {
						pkg.funcs[d.Name.Name] = funcSym{pf: pf, decl: d}
					}
				} else {
					recvName := extractReceiverTypeName(d.Recv.List[0].Type)
					if recvName != "" {
						pkg.methods[methodKey{recvType: recvName, name: d.Name.Name}] = funcSym{pf: pf, decl: d}
					}
				}
			case *ast.GenDecl:
				if d.Tok == token.VAR {
					for _, spec := range d.Specs {
						vs, ok := spec.(*ast.ValueSpec)
						if !ok {
							continue
						}
						for idx, ident := range vs.Names {
							if idx < len(vs.Values) {
								pkg.vars[ident.Name] = varSym{pf: pf, expr: vs.Values[idx]}
							}
						}
					}
				}
			}
		}
	}

	// Pre-scan zero-arg SDKv2 resource constructors so cloned resources (like
	// compute_instance_from_template calling ResourceComputeInstance().Schema) do not
	// claim another resource's schema fields.
	for _, pf := range files {
		for _, reg := range pf.regs {
			if reg.regStruct == "registry.Schema" && reg.schemaType == "registry.SchemaTypeResource" && reg.schemaExpr != nil {
				if call, ok := reg.schemaExpr.(*ast.CallExpr); ok && len(call.Args) == 0 {
					if id, ok := call.Fun.(*ast.Ident); ok {
						pkg.zeroArgResConstructors[id.Name] = reg.name
					}
				}
			}
		}
	}

	return pkg
}

func extractReceiverTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return extractReceiverTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return extractReceiverTypeName(t.X)
	}
	return ""
}

type regEntry struct {
	regStruct  string // "registry.Schema" or "registry.FrameworkResource"
	name       string
	schemaType string
	schemaExpr ast.Expr
	funcExpr   ast.Expr
}

func extractInitRegistrations(pf *parsedVariantFile) []regEntry {
	if !hasResourceRegistrationBytes(pf.origBytes) {
		return nil
	}
	var out []regEntry
	for _, decl := range pf.astFile.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Name.Name != "init" || fd.Body == nil {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Register" {
				return true
			}
			comp, ok := sel.X.(*ast.CompositeLit)
			if !ok || comp.Type == nil {
				return true
			}
			regStruct := pf.exprCode(comp.Type)
			if regStruct != "registry.Schema" && regStruct != "registry.FrameworkResource" {
				return true
			}
			entry := regEntry{regStruct: regStruct}
			for _, elt := range comp.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				switch pf.exprCode(kv.Key) {
				case "Name":
					if bl, ok := kv.Value.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if u, err := strconv.Unquote(bl.Value); err == nil {
							entry.name = u
						}
					}
				case "Type":
					entry.schemaType = pf.exprCode(kv.Value)
				case "Schema":
					entry.schemaExpr = kv.Value
				case "Func":
					entry.funcExpr = kv.Value
				}
			}
			if entry.name != "" {
				out = append(out, entry)
			}
			return true
		})
	}
	return out
}

func (pkg *serviceVariantPkg) indexVariantResources(byName map[string]*ResourceTarget) {
	getOrCreate := func(resName string, kind SDKKind, primaryFile string) *ResourceTarget {
		if existing, ok := byName[resName]; ok {
			return existing
		}
		rt := &ResourceTarget{
			ResourceName: resName,
			Service:      pkg.serviceName,
			Kind:         kind,
			PrimaryFile:  primaryFile,
			Fields:       make(map[string][]*FieldTarget),
		}
		byName[resName] = rt
		return rt
	}

	for _, pf := range pkg.files {
		for _, reg := range pf.regs {
			switch {
			case reg.regStruct == "registry.Schema" && reg.schemaType == "registry.SchemaTypeResource":
				pkg.indexSDKv2Resource(getOrCreate(reg.name, SDKv2, pf.filePath), pf, reg.schemaExpr)

			case reg.regStruct == "registry.FrameworkResource":
				pkg.indexFrameworkResource(getOrCreate(reg.name, PluginFramework, pf.filePath), pf, reg.funcExpr)

			case reg.regStruct == "registry.Schema" && reg.schemaType == "registry.SchemaTypeIAMResource":
				pkg.indexIAMResource(getOrCreate(canonicalIAMResourceName(reg.name), IAM, pf.filePath), pf, reg.schemaExpr)
			}
		}
	}
}

func canonicalIAMResourceName(regName string) string {
	for _, suf := range []string{"_iam_binding", "_iam_member", "_iam_policy", "_iam_audit_config"} {
		if strings.HasSuffix(regName, suf) {
			return strings.TrimSuffix(regName, suf) + "_iam"
		}
	}
	if idx := strings.Index(regName, "_iam_"); idx != -1 {
		return regName[:idx] + "_iam"
	}
	return regName
}

// sdkWalkCtx holds per-resource traversal state for SDKv2 and IAM schema indexing.
type sdkWalkCtx struct {
	pkg          *serviceVariantPkg
	rt           *ResourceTarget
	ownerResName string
	rootFunc     string
	activeFuncs  map[string]bool
	activeVars   map[string]bool
}

type resolvedSchemaMap struct {
	keys    []string
	entries map[string]boundExpr
}

func newResolvedSchemaMap() *resolvedSchemaMap {
	return &resolvedSchemaMap{
		entries: make(map[string]boundExpr),
	}
}

func (m *resolvedSchemaMap) set(key string, val boundExpr) {
	if _, exists := m.entries[key]; !exists {
		m.keys = append(m.keys, key)
	}
	m.entries[key] = val
}

func (m *resolvedSchemaMap) remove(key string) {
	delete(m.entries, key)
}

func (m *resolvedSchemaMap) mergeFrom(other *resolvedSchemaMap) {
	if other == nil {
		return
	}
	for _, k := range other.keys {
		if v, ok := other.entries[k]; ok {
			m.set(k, v)
		}
	}
}

type resolvedResource struct {
	schemaMap  *resolvedSchemaMap
	blockedRef bool
}

func (pkg *serviceVariantPkg) indexSDKv2Resource(rt *ResourceTarget, pf *parsedVariantFile, schemaExpr ast.Expr) {
	if schemaExpr == nil {
		return
	}
	rootFunc := ""
	if call, ok := schemaExpr.(*ast.CallExpr); ok {
		if id, ok := call.Fun.(*ast.Ident); ok {
			rootFunc = id.Name
		}
	}
	ctx := &sdkWalkCtx{
		pkg:          pkg,
		rt:           rt,
		ownerResName: rt.ResourceName,
		rootFunc:     rootFunc,
		activeFuncs:  make(map[string]bool),
		activeVars:   make(map[string]bool),
	}
	res := ctx.evalResourceExpr(pf, schemaExpr, nil, nil, nil, true)
	if res != nil && !res.blockedRef && res.schemaMap != nil {
		ctx.emitSchemaMap("", res.schemaMap, nil)
	}
}

func (pkg *serviceVariantPkg) indexIAMResource(rt *ResourceTarget, pf *parsedVariantFile, schemaExpr ast.Expr) {
	if schemaExpr == nil {
		return
	}
	parentExpr, parentPF := pkg.findIAMParentSchemaExpr(pf, schemaExpr, make(map[string]bool))
	if parentExpr == nil || parentPF == nil {
		return
	}
	ctx := &sdkWalkCtx{
		pkg:          pkg,
		rt:           rt,
		ownerResName: rt.ResourceName,
		activeFuncs:  make(map[string]bool),
		activeVars:   make(map[string]bool),
	}
	if smap := ctx.evalSchemaMapExpr(parentPF, parentExpr, nil, nil, nil); smap != nil {
		ctx.emitSchemaMap("", smap, nil)
	}
}

func (pkg *serviceVariantPkg) findIAMParentSchemaExpr(pf *parsedVariantFile, expr ast.Expr, seen map[string]bool) (ast.Expr, *parsedVariantFile) {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return nil, nil
	}
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		pkgIdent, _ := fun.X.(*ast.Ident)
		if pkgIdent != nil && pkgIdent.Name == "tpgiamresource" && strings.HasPrefix(fun.Sel.Name, "ResourceIam") && len(call.Args) > 0 {
			return call.Args[0], pf
		}
	case *ast.Ident:
		if seen[fun.Name] {
			return nil, nil
		}
		seen[fun.Name] = true
		if fnSym, ok := pkg.funcs[fun.Name]; ok && fnSym.decl.Body != nil {
			var foundExpr ast.Expr
			var foundPF *parsedVariantFile
			ast.Inspect(fnSym.decl.Body, func(n ast.Node) bool {
				if foundExpr != nil {
					return false
				}
				ic, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				e, f := pkg.findIAMParentSchemaExpr(fnSym.pf, ic, seen)
				if e != nil {
					foundExpr = e
					foundPF = f
					return false
				}
				return true
			})
			return foundExpr, foundPF
		}
	}
	return nil, nil
}

func (ctx *sdkWalkCtx) isBlockedOtherResource(fnName string, isDirectRootCall bool) bool {
	if isDirectRootCall && fnName == ctx.rootFunc {
		return false
	}
	owner, ok := ctx.pkg.zeroArgResConstructors[fnName]
	return ok && owner != ctx.ownerResName
}

func (ctx *sdkWalkCtx) evalResourceExpr(
	pf *parsedVariantFile,
	expr ast.Expr,
	params map[string]boundExpr,
	localRes map[string]*resolvedResource,
	localMaps map[string]*resolvedSchemaMap,
	isDirectRootCall bool,
) *resolvedResource {
	if expr == nil {
		return nil
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return ctx.evalResourceExpr(pf, e.X, params, localRes, localMaps, isDirectRootCall)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return ctx.evalResourceExpr(pf, e.X, params, localRes, localMaps, isDirectRootCall)
		}
	case *ast.CompositeLit:
		if !isResourceCompositeLit(pf, e) {
			return nil
		}
		res := &resolvedResource{schemaMap: newResolvedSchemaMap()}
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok && pf.exprCode(kv.Key) == "Schema" {
				res.schemaMap.mergeFrom(ctx.evalSchemaMapExpr(pf, kv.Value, params, localRes, localMaps))
			}
		}
		return res

	case *ast.Ident:
		if r, exists := localRes[e.Name]; exists {
			return r
		}
		if b, ok := params[e.Name]; ok {
			return ctx.evalResourceExpr(b.pf, b.expr, nil, nil, nil, false)
		}
		if ctx.activeVars[e.Name] {
			return nil
		}
		if vs, ok := ctx.pkg.vars[e.Name]; ok {
			ctx.activeVars[e.Name] = true
			defer delete(ctx.activeVars, e.Name)
			return ctx.evalResourceExpr(vs.pf, vs.expr, nil, nil, nil, false)
		}

	case *ast.CallExpr:
		id, ok := e.Fun.(*ast.Ident)
		if !ok {
			return nil
		}
		if ctx.isBlockedOtherResource(id.Name, isDirectRootCall) {
			return &resolvedResource{blockedRef: true}
		}
		if ctx.activeFuncs[id.Name] {
			return nil
		}
		fnSym, ok := ctx.pkg.funcs[id.Name]
		if !ok || fnSym.decl.Body == nil {
			return nil
		}
		bound := bindCallParams(pf, e.Args, fnSym, params)
		ctx.activeFuncs[id.Name] = true
		defer delete(ctx.activeFuncs, id.Name)
		res, _ := ctx.evalFuncBody(fnSym, bound)
		return res
	}
	return nil
}

func isResourceCompositeLit(pf *parsedVariantFile, comp *ast.CompositeLit) bool {
	if comp.Type == nil {
		return false
	}
	ts := pf.exprCode(comp.Type)
	return ts == "schema.Resource" || strings.HasSuffix(ts, ".Resource")
}

func bindCallParams(callerPF *parsedVariantFile, args []ast.Expr, callee funcSym, callerParams map[string]boundExpr) map[string]boundExpr {
	if callee.decl.Type.Params == nil || len(args) == 0 {
		return nil
	}
	var paramNames []string
	for _, field := range callee.decl.Type.Params.List {
		for _, name := range field.Names {
			paramNames = append(paramNames, name.Name)
		}
	}
	if len(paramNames) == 0 {
		return nil
	}
	out := make(map[string]boundExpr, len(paramNames))
	for i, pName := range paramNames {
		if i >= len(args) {
			break
		}
		arg := args[i]
		if id, ok := arg.(*ast.Ident); ok {
			if existing, ok := callerParams[id.Name]; ok {
				out[pName] = existing
				continue
			}
		}
		out[pName] = boundExpr{pf: callerPF, expr: arg}
	}
	return out
}

func (ctx *sdkWalkCtx) evalFuncBody(fnSym funcSym, params map[string]boundExpr) (*resolvedResource, *resolvedSchemaMap) {
	localRes := make(map[string]*resolvedResource)
	localMaps := make(map[string]*resolvedSchemaMap)
	var retRes *resolvedResource
	var retMap *resolvedSchemaMap

	var walkStmts func(stmts []ast.Stmt)
	walkStmts = func(stmts []ast.Stmt) {
		for _, stmt := range stmts {
			switch s := stmt.(type) {
			case *ast.AssignStmt:
				ctx.handleFuncAssign(fnSym.pf, s, params, localRes, localMaps)
			case *ast.DeclStmt:
				if gd, ok := s.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
					for _, sp := range gd.Specs {
						if vs, ok := sp.(*ast.ValueSpec); ok {
							for idx, nm := range vs.Names {
								if idx < len(vs.Values) {
									ctx.bindLocalIdent(fnSym.pf, nm.Name, vs.Values[idx], params, localRes, localMaps)
								}
							}
						}
					}
				}
			case *ast.ExprStmt:
				ctx.handleFuncExprStmt(s.X, localMaps)
			case *ast.IfStmt:
				if s.Body != nil {
					walkStmts(s.Body.List)
				}
				switch el := s.Else.(type) {
				case *ast.BlockStmt:
					walkStmts(el.List)
				case *ast.IfStmt:
					walkStmts([]ast.Stmt{el})
				}
			case *ast.BlockStmt:
				walkStmts(s.List)
			case *ast.ReturnStmt:
				for _, resExpr := range s.Results {
					if r := ctx.evalResourceExpr(fnSym.pf, resExpr, params, localRes, localMaps, false); r != nil {
						if !r.blockedRef {
							if retRes == nil {
								retRes = r
							} else {
								retRes.schemaMap.mergeFrom(r.schemaMap)
							}
						}
					} else if m := ctx.evalSchemaMapExpr(fnSym.pf, resExpr, params, localRes, localMaps); m != nil {
						if retMap == nil {
							retMap = newResolvedSchemaMap()
						}
						retMap.mergeFrom(m)
					}
				}
			}
		}
	}

	walkStmts(fnSym.decl.Body.List)
	return retRes, retMap
}

func (ctx *sdkWalkCtx) bindLocalIdent(
	pf *parsedVariantFile,
	name string,
	rhs ast.Expr,
	params map[string]boundExpr,
	localRes map[string]*resolvedResource,
	localMaps map[string]*resolvedSchemaMap,
) {
	if r := ctx.evalResourceExpr(pf, rhs, params, localRes, localMaps, false); r != nil {
		if r.blockedRef {
			localRes[name] = &resolvedResource{schemaMap: newResolvedSchemaMap()}
		} else {
			localRes[name] = r
		}
	} else if m := ctx.evalSchemaMapExpr(pf, rhs, params, localRes, localMaps); m != nil {
		localMaps[name] = m
	}
}

func (ctx *sdkWalkCtx) handleFuncAssign(
	pf *parsedVariantFile,
	s *ast.AssignStmt,
	params map[string]boundExpr,
	localRes map[string]*resolvedResource,
	localMaps map[string]*resolvedSchemaMap,
) {
	if len(s.Lhs) != len(s.Rhs) {
		return
	}
	for i, lhs := range s.Lhs {
		rhs := s.Rhs[i]
		switch l := lhs.(type) {
		case *ast.Ident:
			ctx.bindLocalIdent(pf, l.Name, rhs, params, localRes, localMaps)
		case *ast.IndexExpr:
			keyLit, ok := l.Index.(*ast.BasicLit)
			if !ok || keyLit.Kind != token.STRING {
				continue
			}
			fieldKey, err := strconv.Unquote(keyLit.Value)
			if err != nil || fieldKey == "" {
				continue
			}
			switch target := l.X.(type) {
			case *ast.Ident:
				if localMaps[target.Name] == nil {
					localMaps[target.Name] = newResolvedSchemaMap()
				}
				localMaps[target.Name].set(fieldKey, boundExpr{pf: pf, expr: rhs})
			case *ast.SelectorExpr:
				if recvIdent, ok := target.X.(*ast.Ident); ok && target.Sel.Name == "Schema" {
					if localRes[recvIdent.Name] == nil {
						localRes[recvIdent.Name] = &resolvedResource{schemaMap: newResolvedSchemaMap()}
					}
					localRes[recvIdent.Name].schemaMap.set(fieldKey, boundExpr{pf: pf, expr: rhs})
				}
			}
		}
	}
}

func (ctx *sdkWalkCtx) handleFuncExprStmt(expr ast.Expr, localMaps map[string]*resolvedSchemaMap) {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return
	}
	if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "delete" {
		if mapId, ok := call.Args[0].(*ast.Ident); ok {
			if keyLit, ok := call.Args[1].(*ast.BasicLit); ok && keyLit.Kind == token.STRING {
				if k, err := strconv.Unquote(keyLit.Value); err == nil {
					if m, exists := localMaps[mapId.Name]; exists {
						m.remove(k)
					}
				}
			}
		}
	}
}

func (ctx *sdkWalkCtx) evalSchemaMapExpr(
	pf *parsedVariantFile,
	expr ast.Expr,
	params map[string]boundExpr,
	localRes map[string]*resolvedResource,
	localMaps map[string]*resolvedSchemaMap,
) *resolvedSchemaMap {
	if expr == nil {
		return nil
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return ctx.evalSchemaMapExpr(pf, e.X, params, localRes, localMaps)
	case *ast.CompositeLit:
		if !isSchemaMapCompositeLit(pf, e) {
			return nil
		}
		out := newResolvedSchemaMap()
		for _, elt := range e.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			kl, ok := kv.Key.(*ast.BasicLit)
			if !ok || kl.Kind != token.STRING {
				continue
			}
			fieldName, err := strconv.Unquote(kl.Value)
			if err != nil || fieldName == "" {
				continue
			}
			out.set(fieldName, boundExpr{pf: pf, expr: kv.Value})
		}
		return out

	case *ast.Ident:
		if m, exists := localMaps[e.Name]; exists {
			return m
		}
		if b, ok := params[e.Name]; ok {
			return ctx.evalSchemaMapExpr(b.pf, b.expr, nil, nil, nil)
		}
		if ctx.activeVars[e.Name] {
			return nil
		}
		if vs, ok := ctx.pkg.vars[e.Name]; ok {
			ctx.activeVars[e.Name] = true
			defer delete(ctx.activeVars, e.Name)
			return ctx.evalSchemaMapExpr(vs.pf, vs.expr, nil, nil, nil)
		}

	case *ast.SelectorExpr:
		if e.Sel.Name == "Schema" {
			r := ctx.evalResourceExpr(pf, e.X, params, localRes, localMaps, false)
			if r == nil || r.blockedRef {
				return newResolvedSchemaMap()
			}
			return r.schemaMap
		}

	case *ast.CallExpr:
		// Support tpgresource.MergeSchemas(m1, m2, ...)
		if isMergeSchemasCall(e.Fun) {
			merged := newResolvedSchemaMap()
			for _, arg := range e.Args {
				merged.mergeFrom(ctx.evalSchemaMapExpr(pf, arg, params, localRes, localMaps))
			}
			return merged
		}
		id, ok := e.Fun.(*ast.Ident)
		if !ok {
			return nil
		}
		if ctx.isBlockedOtherResource(id.Name, false) {
			return newResolvedSchemaMap()
		}
		if ctx.activeFuncs[id.Name] {
			return nil
		}
		fnSym, ok := ctx.pkg.funcs[id.Name]
		if !ok || fnSym.decl.Body == nil {
			return nil
		}
		bound := bindCallParams(pf, e.Args, fnSym, params)
		ctx.activeFuncs[id.Name] = true
		defer delete(ctx.activeFuncs, id.Name)
		_, smap := ctx.evalFuncBody(fnSym, bound)
		return smap
	}
	return nil
}

func isSchemaMapCompositeLit(pf *parsedVariantFile, comp *ast.CompositeLit) bool {
	mt, ok := comp.Type.(*ast.MapType)
	if !ok {
		return false
	}
	ts := pf.exprCode(mt)
	return strings.Contains(ts, "schema.Schema")
}

func isMergeSchemasCall(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name == "MergeSchemas"
	case *ast.SelectorExpr:
		return f.Sel.Name == "MergeSchemas"
	default:
		return false
	}
}

func unwrapAddrComposite(expr ast.Expr) (*ast.CompositeLit, bool) {
	if cl, ok := expr.(*ast.CompositeLit); ok {
		return cl, true
	}
	if ue, ok := expr.(*ast.UnaryExpr); ok && ue.Op == token.AND {
		cl, ok := ue.X.(*ast.CompositeLit)
		return cl, ok
	}
	return nil, false
}

func joinFieldPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func (ctx *sdkWalkCtx) emitSchemaMap(prefix string, smap *resolvedSchemaMap, params map[string]boundExpr) {
	if smap == nil {
		return
	}
	for _, key := range smap.keys {
		if be, ok := smap.entries[key]; ok {
			ctx.walkSDKv2FieldExpr(joinFieldPath(prefix, key), be.pf, be.expr, params)
		}
	}
}

func (ctx *sdkWalkCtx) walkSDKv2FieldExpr(fieldPath string, pf *parsedVariantFile, expr ast.Expr, params map[string]boundExpr) {
	if expr == nil {
		return
	}
	if comp, ok := unwrapAddrComposite(expr); ok {
		if comp.Type != nil && isResourceCompositeLit(pf, comp) {
			return
		}
		appendUniqueFieldTarget(ctx.rt, fieldPath, buildFieldTarget(pf, comp, fieldPath))

		for _, elt := range comp.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok && pf.exprCode(kv.Key) == "Elem" {
				ctx.walkSDKv2ElemExpr(fieldPath, pf, kv.Value, params)
			}
		}
		return
	}

	switch e := expr.(type) {
	case *ast.ParenExpr:
		ctx.walkSDKv2FieldExpr(fieldPath, pf, e.X, params)
	case *ast.Ident:
		if b, ok := params[e.Name]; ok {
			ctx.walkSDKv2FieldExpr(fieldPath, b.pf, b.expr, nil)
			return
		}
		if ctx.activeVars[e.Name] {
			return
		}
		if vs, ok := ctx.pkg.vars[e.Name]; ok {
			ctx.activeVars[e.Name] = true
			defer delete(ctx.activeVars, e.Name)
			ctx.walkSDKv2FieldExpr(fieldPath, vs.pf, vs.expr, nil)
		}
	case *ast.CallExpr:
		id, ok := e.Fun.(*ast.Ident)
		if !ok || ctx.isBlockedOtherResource(id.Name, false) || ctx.activeFuncs[id.Name] {
			return
		}
		fnSym, ok := ctx.pkg.funcs[id.Name]
		if !ok || fnSym.decl.Body == nil {
			return
		}
		bound := bindCallParams(pf, e.Args, fnSym, params)
		ctx.activeFuncs[id.Name] = true
		defer delete(ctx.activeFuncs, id.Name)
		ctx.walkReturnedSchemaExprs(fieldPath, fnSym, bound)
	}
}

func (ctx *sdkWalkCtx) walkReturnedSchemaExprs(fieldPath string, fnSym funcSym, params map[string]boundExpr) {
	localSchemaVars := make(map[string]ast.Expr)
	ast.Inspect(fnSym.decl.Body, func(n ast.Node) bool {
		if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
			return false
		}
		switch st := n.(type) {
		case *ast.AssignStmt:
			if len(st.Lhs) == len(st.Rhs) {
				for i := range st.Lhs {
					if id, ok := st.Lhs[i].(*ast.Ident); ok {
						localSchemaVars[id.Name] = st.Rhs[i]
					}
				}
			}
		case *ast.ReturnStmt:
			for _, res := range st.Results {
				target := res
				if id, ok := res.(*ast.Ident); ok {
					if v, exists := localSchemaVars[id.Name]; exists {
						target = v
					}
				}
				ctx.walkSDKv2FieldExpr(fieldPath, fnSym.pf, target, params)
			}
		}
		return true
	})
}

func (ctx *sdkWalkCtx) walkSDKv2ElemExpr(fieldPath string, pf *parsedVariantFile, elemExpr ast.Expr, params map[string]boundExpr) {
	if res := ctx.evalResourceExpr(pf, elemExpr, params, nil, nil, false); res != nil && !res.blockedRef && res.schemaMap != nil {
		ctx.emitSchemaMap(fieldPath, res.schemaMap, params)
	}
}

// --- Plugin Framework Indexing ---

type fwWalkCtx struct {
	pkg         *serviceVariantPkg
	rt          *ResourceTarget
	activeFuncs map[string]bool
	activeVars  map[string]bool
}

func (pkg *serviceVariantPkg) indexFrameworkResource(rt *ResourceTarget, pf *parsedVariantFile, funcExpr ast.Expr) {
	if funcExpr == nil {
		return
	}
	recvType := pkg.resolveFrameworkReceiverType(pf, funcExpr)
	if recvType == "" {
		return
	}
	schemaMethod, ok := pkg.methods[methodKey{recvType: recvType, name: "Schema"}]
	if !ok || schemaMethod.decl.Body == nil {
		return
	}

	ctx := &fwWalkCtx{
		pkg:         pkg,
		rt:          rt,
		activeFuncs: make(map[string]bool),
		activeVars:  make(map[string]bool),
	}

	// Find resp.Schema = ... inside Schema method
	ast.Inspect(schemaMethod.decl.Body, func(n ast.Node) bool {
		if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
			return false
		}
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
			return true
		}
		sel, ok := as.Lhs[0].(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Schema" {
			return true
		}
		ctx.walkFrameworkRootSchema(schemaMethod.pf, as.Rhs[0])
		return false
	})
}

func (pkg *serviceVariantPkg) resolveFrameworkReceiverType(pf *parsedVariantFile, funcExpr ast.Expr) string {
	var body *ast.BlockStmt
	switch f := funcExpr.(type) {
	case *ast.Ident:
		fnSym, ok := pkg.funcs[f.Name]
		if !ok {
			return ""
		}
		body = fnSym.decl.Body
	case *ast.FuncLit:
		body = f.Body
	}
	if body == nil {
		return ""
	}

	localTypes := make(map[string]string)
	var found string
	ast.Inspect(body, func(n ast.Node) bool {
		if found != "" {
			return false
		}
		switch st := n.(type) {
		case *ast.AssignStmt:
			if len(st.Lhs) == 1 && len(st.Rhs) == 1 {
				if id, ok := st.Lhs[0].(*ast.Ident); ok {
					if tn := extractConstructedStructName(st.Rhs[0]); tn != "" {
						localTypes[id.Name] = tn
					}
				}
			}
		case *ast.ReturnStmt:
			for _, r := range st.Results {
				if tn := extractConstructedStructName(r); tn != "" {
					found = tn
					return false
				}
				if id, ok := r.(*ast.Ident); ok {
					if tn, exists := localTypes[id.Name]; exists {
						found = tn
						return false
					}
				}
			}
		}
		return true
	})
	return found
}

func extractConstructedStructName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return extractConstructedStructName(e.X)
		}
	case *ast.CompositeLit:
		if id, ok := e.Type.(*ast.Ident); ok {
			return id.Name
		}
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && id.Name == "new" && len(e.Args) == 1 {
			if tid, ok := e.Args[0].(*ast.Ident); ok {
				return tid.Name
			}
		}
	}
	return ""
}

func (ctx *fwWalkCtx) walkFrameworkRootSchema(pf *parsedVariantFile, expr ast.Expr) {
	comp, compPF := ctx.resolveFrameworkComposite(pf, expr)
	if comp == nil || compPF == nil {
		return
	}
	hasDesc, curDesc, isLitOrMissing, meta := inspectCompositeDescription(compPF, comp)
	ctx.rt.HasResDescription = hasDesc
	ctx.rt.CurrentResDesc = curDesc
	ctx.rt.CanPatchResDesc = isLitOrMissing
	ctx.rt.resPatchMeta = meta

	ctx.walkFrameworkContainerFields("", compPF, comp)
}

func (ctx *fwWalkCtx) resolveFrameworkComposite(pf *parsedVariantFile, expr ast.Expr) (*ast.CompositeLit, *parsedVariantFile) {
	if comp, ok := unwrapAddrComposite(expr); ok {
		return comp, pf
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if ctx.activeVars[e.Name] {
			return nil, nil
		}
		if vs, ok := ctx.pkg.vars[e.Name]; ok {
			ctx.activeVars[e.Name] = true
			defer delete(ctx.activeVars, e.Name)
			return ctx.resolveFrameworkComposite(vs.pf, vs.expr)
		}
	case *ast.CallExpr:
		id, ok := e.Fun.(*ast.Ident)
		if !ok || ctx.activeFuncs[id.Name] {
			return nil, nil
		}
		fnSym, ok := ctx.pkg.funcs[id.Name]
		if !ok || fnSym.decl.Body == nil {
			return nil, nil
		}
		ctx.activeFuncs[id.Name] = true
		defer delete(ctx.activeFuncs, id.Name)
		var foundComp *ast.CompositeLit
		ast.Inspect(fnSym.decl.Body, func(n ast.Node) bool {
			if foundComp != nil {
				return false
			}
			if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
				return false
			}
			if ret, ok := n.(*ast.ReturnStmt); ok {
				for _, r := range ret.Results {
					if c, ok := unwrapAddrComposite(r); ok {
						foundComp = c
						return false
					}
				}
			}
			return true
		})
		if foundComp != nil {
			return foundComp, fnSym.pf
		}
	}
	return nil, nil
}

func (ctx *fwWalkCtx) walkFrameworkContainerFields(prefix string, pf *parsedVariantFile, comp *ast.CompositeLit) {
	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		switch pf.exprCode(kv.Key) {
		case "Attributes", "Blocks":
			ctx.walkFrameworkFieldMap(prefix, pf, kv.Value)
		case "NestedObject":
			if nestedComp, nestedPF := ctx.resolveFrameworkComposite(pf, kv.Value); nestedComp != nil && nestedPF != nil {
				ctx.walkFrameworkContainerFields(prefix, nestedPF, nestedComp)
			}
		}
	}
}

func (ctx *fwWalkCtx) walkFrameworkFieldMap(prefix string, pf *parsedVariantFile, mapExpr ast.Expr) {
	comp, compPF := ctx.resolveFrameworkComposite(pf, mapExpr)
	if comp == nil || compPF == nil {
		return
	}
	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		kl, ok := kv.Key.(*ast.BasicLit)
		if !ok || kl.Kind != token.STRING {
			continue
		}
		name, err := strconv.Unquote(kl.Value)
		if err != nil || name == "" {
			continue
		}
		fieldPath := joinFieldPath(prefix, name)
		fieldComp, fieldPF := ctx.resolveFrameworkComposite(compPF, kv.Value)
		if fieldComp == nil || fieldPF == nil {
			continue
		}
		appendUniqueFieldTarget(ctx.rt, fieldPath, buildFieldTarget(fieldPF, fieldComp, fieldPath))
		ctx.walkFrameworkContainerFields(fieldPath, fieldPF, fieldComp)
	}
}

// --- Composite Literal Inspection & Insertion Metadata ---

var scalarAnchorKeys = map[string]bool{
	"Version":     true,
	"Type":        true,
	"ElementType": true,
	"Required":    true,
	"Optional":    true,
	"Computed":    true,
	"ForceNew":    true,
	"Sensitive":   true,
	"WriteOnly":   true,
	"Default":     true,
	"MaxItems":    true,
	"MinItems":    true,
}

func buildFieldTarget(pf *parsedVariantFile, comp *ast.CompositeLit, fieldPath string) *FieldTarget {
	hasDesc, curDesc, isLitOrMissing, meta := inspectCompositeDescription(pf, comp)
	return &FieldTarget{
		Path:               fieldPath,
		FilePath:           pf.filePath,
		TargetID:           fmt.Sprintf("%s:%d", pf.filePath, meta.compStart),
		HasDescription:     hasDesc,
		CurrentDescription: curDesc,
		IsLiteralOrMissing: isLitOrMissing,
		patchMeta:          meta,
	}
}

func inspectCompositeDescription(pf *parsedVariantFile, comp *ast.CompositeLit) (hasDesc bool, currentDesc string, isLitOrMissing bool, meta compositePatchMeta) {
	compStart := pf.offset(comp.Pos())
	lbraceOffset := pf.offset(comp.Lbrace)
	rbraceOffset := pf.offset(comp.Rbrace)

	meta = compositePatchMeta{
		filePath:  pf.filePath,
		origBytes: pf.origBytes,
		compStart: compStart,
	}

	var descKVs []*ast.KeyValueExpr
	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		k := pf.exprCode(kv.Key)
		if k == "Description" || k == "MarkdownDescription" {
			descKVs = append(descKVs, kv)
		}
	}

	if len(descKVs) > 0 {
		hasDesc = true
		var firstVal string
		var spans []byteSpan
		for idx, kv := range descKVs {
			bl, ok := kv.Value.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return true, "", false, meta
			}
			vStart, vEnd := pf.offset(bl.Pos()), pf.offset(bl.End())
			unq, ok := unquoteGoLiteralInSource(pf.origBytes, vStart, vEnd, pf.isTmpl)
			if !ok || (idx > 0 && unq != firstVal) {
				return true, "", false, meta
			}
			firstVal = unq
			spans = append(spans, byteSpan{start: vStart, end: vEnd})
		}
		meta.descSpans = spans
		return true, firstVal, true, meta
	}

	// Description is missing: compute exact non-overlapping insertion position and indentation.
	isLitOrMissing = true
	src := pf.origBytes
	if !bytes.Contains(src[lbraceOffset:rbraceOffset], []byte("\n")) {
		if len(comp.Elts) == 0 {
			meta.insertOffset = rbraceOffset
			meta.insertPrefix = "Description: "
		} else if lastEnd := pf.offset(comp.Elts[len(comp.Elts)-1].End()); bytes.Contains(src[lastEnd:rbraceOffset], []byte(",")) {
			meta.insertOffset = rbraceOffset
			meta.insertPrefix = " Description: "
			meta.insertSuffix = ","
		} else {
			meta.insertOffset = lastEnd
			meta.insertPrefix = ", Description: "
		}
		return false, "", true, meta
	}

	// Multi-line composite literal
	compScope := pf.tmpl.condScopeKey(lbraceOffset)
	fieldIndent := detectCompositeFieldIndent(pf, comp, lbraceOffset, rbraceOffset, compScope)

	bestAnchorLineEnd := -1
	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		keyName := pf.exprCode(kv.Key)
		if !scalarAnchorKeys[keyName] {
			continue
		}
		kvStart := pf.offset(kv.Pos())
		kvEnd := pf.offset(kv.End())
		if pf.tmpl.condScopeKey(kvStart) != compScope || pf.tmpl.condScopeKey(kvEnd) != compScope {
			continue
		}
		lineEnd := findLineEnd(src, kvEnd)
		if lineEnd >= rbraceOffset || lineEnd >= len(src) {
			continue
		}
		if pf.tmpl.condScopeKey(lineEnd) != compScope {
			continue
		}
		if hasCommaBeforeLineComment(src[kvEnd:lineEnd]) {
			bestAnchorLineEnd = lineEnd
		}
	}

	meta.insertPrefix = fieldIndent + "Description: "
	meta.insertSuffix = ",\n"
	if bestAnchorLineEnd >= 0 {
		meta.insertOffset = bestAnchorLineEnd + 1
	} else if lbraceLineEnd := findLineEnd(src, lbraceOffset+1); lbraceLineEnd < rbraceOffset && lbraceLineEnd < len(src) && isBlankOrLineComment(src[lbraceOffset+1:lbraceLineEnd]) {
		meta.insertOffset = lbraceLineEnd + 1
	} else {
		meta.insertOffset = findLineStart(src, rbraceOffset)
	}
	return hasDesc, currentDesc, isLitOrMissing, meta
}

func detectCompositeFieldIndent(pf *parsedVariantFile, comp *ast.CompositeLit, lbraceOffset, rbraceOffset int, compScope string) string {
	src := pf.origBytes
	lbraceLineStart := findLineStart(src, lbraceOffset)
	for pass := range 2 {
		for _, elt := range comp.Elts {
			eltStart := pf.offset(elt.Pos())
			if pass == 0 && pf.tmpl.condScopeKey(eltStart) != compScope {
				continue
			}
			if lineStart := findLineStart(src, eltStart); lineStart > lbraceLineStart {
				return leadingHorizontalSpace(src[lineStart:eltStart])
			}
		}
	}
	return leadingHorizontalSpace(src[findLineStart(src, rbraceOffset):rbraceOffset]) + "\t"
}

func findLineStart(src []byte, offset int) int {
	return bytes.LastIndexByte(src[:min(offset, len(src))], '\n') + 1
}

func findLineEnd(src []byte, offset int) int {
	i := max(offset, 0)
	if j := bytes.IndexByte(src[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(src)
}

func leadingHorizontalSpace(b []byte) string {
	return string(b[:len(b)-len(bytes.TrimLeft(b, " \t"))])
}

func hasCommaBeforeLineComment(b []byte) bool {
	for i := range len(b) {
		if b[i] == ',' {
			return true
		}
		if b[i] == '/' && i+1 < len(b) && (b[i+1] == '/' || b[i+1] == '*') {
			return false
		}
	}
	return false
}

func isBlankOrLineComment(b []byte) bool {
	t := bytes.TrimLeft(b, " \t\r")
	return len(t) == 0 || bytes.HasPrefix(t, []byte("//"))
}
