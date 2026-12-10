package repocheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
)

// A goPkg is one directory's non-test Go files.
type goPkg struct {
	dir     string // under the root
	files   []goFile
	consts  map[string]bool          // its package-level constants
	strs    map[string]string        // those of them that are a string literal, by name
	funcs   map[string]*ast.FuncDecl // its functions (not methods), by name
	parents map[ast.Node]ast.Node    // each node's parent, across its files
}

type goFile struct {
	rel string
	f   *ast.File
}

// TextInArgv is N8's rule: every process the program starts has a fixed
// argv, so no source, LLM or device text becomes an argument. In non-test Go
// files outside testdata/:
//   - exec.Command and exec.CommandContext take only string literals and
//     package constants, never a spread slice;
//   - or, following one indirection as herdr-pager's check does (the copied
//     link's LocalHostName and KnownNetworks), exec.Command(v[0], v[1:]...)
//     where v is the variadic parameter of a function literal, used nowhere
//     else, that's passed straight to a function of the package, which uses
//     that parameter only to call it, each time with constants;
//   - nothing builds an exec.Cmd by hand, uses exec.Command other than by
//     calling it, imports os/exec with a dot, or starts a process with
//     os.StartProcess or syscall's Exec, ForkExec or StartProcess.
//
// It has three exceptions. Doctor's question to the firewall about this
// binary (asksAboutItself): where the rule wants constants, internal/doctor
// may pass socketfilterfw --getappblocked and its own ownPath's result. Make
// dist's builder (distLaunch): tools/dist's three named launches of the
// build's tools may pass paths. And the setup page's Start serve now
// (brewLaunch, phase 6's D78): internal/setup's startBrew may launch its
// brew parameter with services start llm-bar, when every caller passes
// brewFor(executable()).
func TextInArgv(root string) ([]Violation, error) {
	fset := token.NewFileSet()
	pkgs := map[string]*goPkg{}
	var dirs []string
	err := walk(root, func(rel string, data []byte) error {
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || strings.Contains("/"+rel, "/testdata/") {
			return nil
		}
		f, err := parser.ParseFile(fset, rel, data, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("repocheck: %w", err)
		}
		dir := path.Dir(rel)
		p := pkgs[dir]
		if p == nil {
			p = &goPkg{dir: dir, consts: map[string]bool{}, strs: map[string]string{}, funcs: map[string]*ast.FuncDecl{}, parents: map[ast.Node]ast.Node{}}
			pkgs[dir] = p
			dirs = append(dirs, dir)
		}
		p.add(rel, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var vs []Violation
	for _, dir := range dirs {
		vs = append(vs, pkgs[dir].launches(fset)...)
	}
	return vs, nil
}

func (p *goPkg) add(rel string, f *ast.File) {
	p.files = append(p.files, goFile{rel, f})
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			if d.Tok == token.CONST {
				for _, s := range d.Specs {
					vs := s.(*ast.ValueSpec)
					for i, n := range vs.Names {
						p.consts[n.Name] = true
						if i < len(vs.Values) {
							if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
								p.strs[n.Name], _ = strconv.Unquote(lit.Value)
							}
						}
					}
				}
			}
		case *ast.FuncDecl:
			if d.Recv == nil {
				p.funcs[d.Name.Name] = d
			}
		}
	}
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if len(stack) > 0 {
			p.parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
}

// launches finds the package's launches that break the rule.
func (p *goPkg) launches(fset *token.FileSet) []Violation {
	var vs []Violation
	for _, gf := range p.files {
		paths := map[string]string{} // a name in this file -> the import path it names
		for _, imp := range gf.f.Imports {
			ip, _ := strconv.Unquote(imp.Path.Value)
			if ip != "os/exec" && ip != "os" && ip != "syscall" {
				continue
			}
			name := path.Base(ip)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			if name == "." {
				vs = append(vs, Violation{gf.rel, fset.Position(imp.Pos()).Line, "imports " + ip + " with a dot, which hides its launches"})
			}
			paths[name] = ip
		}
		is := func(importPath, x string) bool { return x != "" && paths[x] == importPath }
		ast.Inspect(gf.f, func(n ast.Node) bool {
			why := ""
			switch n := n.(type) {
			case *ast.CallExpr:
				x, fn := qualified(n.Fun)
				switch {
				case is("os/exec", x) && (fn == "Command" || fn == "CommandContext"):
					args := n.Args
					if fn == "CommandContext" && len(args) > 0 {
						args = args[1:]
					}
					why = p.argvWhy(n, args)
					if why != "" && p.distLaunch(n) {
						why = ""
					}
					if why != "" && p.brewLaunch(n, args) {
						why = ""
						vs = append(vs, p.brewCallers(fset)...)
					}
				case is("os", x) && fn == "StartProcess", is("syscall", x) && (fn == "Exec" || fn == "ForkExec" || fn == "StartProcess"):
					why = "starts a process with " + x + "." + fn + "; use exec.Command with constants"
				}
			case *ast.SelectorExpr:
				x, name := qualified(n)
				switch parent := p.parents[n]; {
				case is("os/exec", x) && (name == "Command" || name == "CommandContext"):
					if call, ok := parent.(*ast.CallExpr); !ok || call.Fun != n {
						why = "uses exec." + name + " other than by calling it, so its calls can't all be checked"
					}
				case is("os/exec", x) && name == "Cmd":
					if _, ok := parent.(*ast.StarExpr); !ok {
						why = "builds an exec.Cmd by hand"
					}
				}
			}
			if why != "" {
				vs = append(vs, Violation{gf.rel, fset.Position(n.Pos()).Line, why})
			}
			return true
		})
	}
	return vs
}

// qualified is pkg and name of an expression pkg.name.
func qualified(e ast.Expr) (pkg, name string) {
	if s, ok := e.(*ast.SelectorExpr); ok {
		if x, ok := s.X.(*ast.Ident); ok {
			return x.Name, s.Sel.Name
		}
	}
	return "", ""
}

// constant is whether every one of args is a string literal or a constant
// of the package.
func (p *goPkg) constant(args []ast.Expr) bool {
	for _, a := range args {
		switch a := a.(type) {
		case *ast.BasicLit:
			if a.Kind != token.STRING {
				return false
			}
		case *ast.Ident:
			if !p.consts[a.Name] {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// argvWhy is why the launch call, with its argv args, breaks the rule, or "".
func (p *goPkg) argvWhy(call *ast.CallExpr, args []ast.Expr) string {
	if !call.Ellipsis.IsValid() && (p.constant(args) || p.asksAboutItself(args)) {
		return ""
	}
	const notConstant = "an argument that isn't a constant"
	v := spread(call, args)
	if v == "" {
		return notConstant
	}
	var lit *ast.FuncLit
	for n := p.parents[call]; n != nil && lit == nil; n = p.parents[n] {
		if _, ok := n.(*ast.FuncDecl); ok {
			break
		}
		lit, _ = n.(*ast.FuncLit)
	}
	if lit == nil {
		return notConstant
	}
	params := paramNames(lit.Type)
	if len(params) == 0 || params[len(params)-1] != v || uses(lit.Body, v) != 2 {
		return notConstant + ", nor a function literal's own parameter used only for this launch"
	}
	outer, ok := p.parents[lit].(*ast.CallExpr)
	if !ok {
		return "a launch in a function value that isn't passed straight to a function of the package"
	}
	g, ok := outer.Fun.(*ast.Ident)
	j := -1
	for i, a := range outer.Args {
		if a == ast.Expr(lit) {
			j = i
		}
	}
	if !ok || p.funcs[g.Name] == nil || j < 0 {
		return "a launch in a function value that isn't passed straight to a function of the package"
	}
	gd := p.funcs[g.Name]
	gp := paramNames(gd.Type)
	if j >= len(gp) || gp[j] == "" || gp[j] == "_" {
		return "a launch in a function value passed where " + g.Name + " has no named parameter"
	}
	r := gp[j]
	why := ""
	ast.Inspect(gd.Body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || id.Name != r || why != "" {
			return why == ""
		}
		c, ok := p.parents[id].(*ast.CallExpr)
		switch {
		case !ok || c.Fun != ast.Expr(id):
			why = fmt.Sprintf("%s uses %s other than by calling it, so its argv can't all be checked", g.Name, r)
		case c.Ellipsis.IsValid() || !(p.constant(c.Args) || p.asksAboutItself(c.Args)):
			why = fmt.Sprintf("%s calls %s with an argument that isn't a constant", g.Name, r)
		}
		return why == ""
	})
	return why
}

// The rule's one exception (the owner's decision of 2026-11-25, ADR 0023, as
// herdr-pager's checkpoint 7.2): doctor asks the firewall whether this binary
// is blocked. socketfilterfw lists an unsigned binary allowed with --add and
// --unblockapp nowhere else, so the question has to name it.
const (
	firewallPackage = "internal/doctor"
	firewallProgram = "/usr/libexec/ApplicationFirewall/socketfilterfw"
	firewallAsk     = "--getappblocked"
	ownPathFunc     = "ownPath" // returns this binary's own resolved path
)

// The rule's exception for make dist's builder (the phase 4 code review's
// C6): tools/dist is the maintainer's release tool, never run by serve, and
// these functions of it launch the build's tools with paths in the
// maintainer's own tree, never source, LLM or device text. Any other launch
// in tools/dist is held to the rule.
const distPackage = "tools/dist"

var distLaunches = []string{
	"buildFirmware", // /bin/sh -c <a constant script> sh <export.sh> <device/> <dir>
	"imageCheck",    // go run ./tools/imagecheck -partitions <csv> <images>
	"goBuild",       // go build <hostFlags> -o <bin> ./cmd/llm-bar
}

// distLaunch is whether call, in distPackage, is in one of distLaunches.
func (p *goPkg) distLaunch(call *ast.CallExpr) bool {
	if p.dir != distPackage {
		return false
	}
	for n := p.parents[call]; n != nil; n = p.parents[n] {
		if fd, ok := n.(*ast.FuncDecl); ok {
			return fd.Recv == nil && slices.Contains(distLaunches, fd.Name.Name)
		}
	}
	return false
}

// The rule's third exception (the owner's decision of 2026-12-08, phase 6's
// D78, ADR 0026): the setup page's Start serve now runs Homebrew's brew
// services start llm-bar, the brew being the one in the prefix this llm-bar
// was installed in. Only in brewPackage, only in brewFunc, whose brewParam
// is the program and brewArgs the arguments; and that parameter is followed
// one level, to brewFunc's callers: brewRunner's default, and calls of
// either that pass brewForFunc(brewExe()), this llm-bar's own path.
const (
	brewPackage = "internal/setup"
	brewFunc    = "startBrew"  // startBrew(ctx, brew string, env []string)
	brewParam   = "brew"       // its program
	brewRunner  = "runBrew"    // the seam, var runBrew = startBrew
	brewForFunc = "brewFor"    // <prefix>/bin/brew, from an llm-bar's path
	brewExe     = "executable" // this llm-bar's resolved path
)

// brewArgs are the launch's arguments, after its program.
var brewArgs = []string{"services", "start", "llm-bar"}

// brewLaunch is whether call, with its argv args, is the launch brewFunc
// may make: in brewPackage, directly in the body of the package's function
// brewFunc, its program the parameter brewParam, used nowhere else there,
// then exactly brewArgs, each a string literal or a constant.
func (p *goPkg) brewLaunch(call *ast.CallExpr, args []ast.Expr) bool {
	if p.dir != brewPackage || call.Ellipsis.IsValid() || len(args) != 1+len(brewArgs) {
		return false
	}
	var fd *ast.FuncDecl
	for n := p.parents[call]; n != nil && fd == nil; n = p.parents[n] {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.FuncDecl:
			fd = n
		}
	}
	if fd == nil || fd.Recv != nil || fd.Name.Name != brewFunc || p.funcs[brewFunc] != fd || !slices.Contains(paramNames(fd.Type), brewParam) {
		return false
	}
	if id, ok := args[0].(*ast.Ident); !ok || id.Name != brewParam || uses(fd.Body, brewParam) != 1 {
		return false
	}
	for i, want := range brewArgs {
		if p.str(args[1+i]) != want {
			return false
		}
	}
	return true
}

// brewCallers are the violations among brewFunc's callers, once brewLaunch
// has allowed its launch: every use of brewFunc or brewRunner, in the
// package's non-test files, is a call whose second argument is
// brewForFunc(brewExe()), or brewRunner's package-level declaration with
// brewFunc as its value; and nothing assigns brewExe.
func (p *goPkg) brewCallers(fset *token.FileSet) []Violation {
	var vs []Violation
	for _, gf := range p.files {
		ast.Inspect(gf.f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			why := ""
			parent := p.parents[id]
			switch id.Name {
			case brewFunc, brewRunner:
				if fd, ok := parent.(*ast.FuncDecl); ok && fd.Name == id && id.Name == brewFunc {
					return true // its declaration
				}
				if spec, ok := parent.(*ast.ValueSpec); ok && p.runnerSpec(spec) {
					return true // var runBrew = startBrew
				}
				call, ok := parent.(*ast.CallExpr)
				switch {
				case !ok || call.Fun != ast.Expr(id):
					why = "uses " + id.Name + " other than by calling it, so the brew it runs can't be checked"
				case call.Ellipsis.IsValid() || len(call.Args) != 3 || !p.ownBrew(call.Args[1]):
					why = "calls " + id.Name + " with a brew other than " + brewForFunc + "(" + brewExe + "())"
				}
			case brewExe:
				if a, ok := parent.(*ast.AssignStmt); ok && slices.Contains(a.Lhs, ast.Expr(id)) {
					why = "assigns " + brewExe + ", whose result names the brew " + brewFunc + " runs"
				}
			}
			if why != "" {
				vs = append(vs, Violation{gf.rel, fset.Position(id.Pos()).Line, why})
			}
			return true
		})
	}
	return vs
}

// runnerSpec is whether vs is brewRunner's package-level declaration, with
// brewFunc, as itself, its one value.
func (p *goPkg) runnerSpec(vs *ast.ValueSpec) bool {
	gd, ok := p.parents[vs].(*ast.GenDecl)
	if !ok || gd.Tok != token.VAR || len(vs.Names) != 1 || vs.Names[0].Name != brewRunner || len(vs.Values) != 1 {
		return false
	}
	if _, ok := p.parents[gd].(*ast.File); !ok {
		return false
	}
	v, ok := vs.Values[0].(*ast.Ident)
	return ok && v.Name == brewFunc
}

// ownBrew is whether e is exactly brewForFunc(brewExe()): a call of the
// package's function brewForFunc on a call of brewExe with no arguments,
// neither name declared again around it.
func (p *goPkg) ownBrew(e ast.Expr) bool {
	outer, ok := e.(*ast.CallExpr)
	if !ok || outer.Ellipsis.IsValid() || len(outer.Args) != 1 {
		return false
	}
	f, ok := outer.Fun.(*ast.Ident)
	if !ok || f.Name != brewForFunc || p.funcs[brewForFunc] == nil || p.shadowed(f) {
		return false
	}
	inner, ok := outer.Args[0].(*ast.CallExpr)
	if !ok || len(inner.Args) != 0 {
		return false
	}
	x, ok := inner.Fun.(*ast.Ident)
	return ok && x.Name == brewExe && !p.shadowed(x)
}

// asksAboutItself is whether args, in firewallPackage, are exactly
// socketfilterfw --getappblocked (string literals or constants with those
// values) and a direct call of the package's own function ownPath, with no
// parameter or local of that name around the call.
func (p *goPkg) asksAboutItself(args []ast.Expr) bool {
	if p.dir != firewallPackage || len(args) != 3 || p.str(args[0]) != firewallProgram || p.str(args[1]) != firewallAsk {
		return false
	}
	c, ok := args[2].(*ast.CallExpr)
	if !ok || c.Ellipsis.IsValid() {
		return false
	}
	id, ok := c.Fun.(*ast.Ident)
	return ok && id.Name == ownPathFunc && p.funcs[ownPathFunc] != nil && !p.shadowed(id)
}

// str is the value of a string literal or of a package constant that is
// one, else "".
func (p *goPkg) str(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			s, _ := strconv.Unquote(e.Value)
			return s
		}
	case *ast.Ident:
		return p.strs[e.Name]
	}
	return ""
}

// shadowed is whether a function around id declares id's name: as a
// parameter, a result or receiver, or a local anywhere in its body.
func (p *goPkg) shadowed(id *ast.Ident) bool {
	name := id.Name
	declares := func(fields ...*ast.FieldList) bool {
		for _, fl := range fields {
			if fl == nil {
				continue
			}
			for _, f := range fl.List {
				for _, n := range f.Names {
					if n.Name == name {
						return true
					}
				}
			}
		}
		return false
	}
	local := func(body *ast.BlockStmt) bool {
		found := false
		ast.Inspect(body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				if n.Tok == token.DEFINE {
					for _, l := range n.Lhs {
						if l, ok := l.(*ast.Ident); ok && l.Name == name {
							found = true
						}
					}
				}
			case *ast.ValueSpec:
				for _, l := range n.Names {
					if l.Name == name {
						found = true
					}
				}
			case *ast.FuncLit:
				if declares(n.Type.Params, n.Type.Results) {
					found = true
				}
			}
			return !found
		})
		return found
	}
	for n := p.parents[id]; n != nil; n = p.parents[n] {
		switch n := n.(type) {
		case *ast.FuncLit:
			if declares(n.Type.Params, n.Type.Results) || local(n.Body) {
				return true
			}
		case *ast.FuncDecl:
			return declares(n.Recv, n.Type.Params, n.Type.Results) || (n.Body != nil && local(n.Body))
		}
	}
	return false
}

// spread is v when args are exactly v[0], v[1:]..., else "".
func spread(call *ast.CallExpr, args []ast.Expr) string {
	if len(args) != 2 || !call.Ellipsis.IsValid() {
		return ""
	}
	first, ok1 := args[0].(*ast.IndexExpr)
	rest, ok2 := args[1].(*ast.SliceExpr)
	if !ok1 || !ok2 || rest.High != nil || rest.Max != nil {
		return ""
	}
	v1, ok1 := first.X.(*ast.Ident)
	v2, ok2 := rest.X.(*ast.Ident)
	zero, ok3 := first.Index.(*ast.BasicLit)
	one, ok4 := rest.Low.(*ast.BasicLit)
	if !ok1 || !ok2 || !ok3 || !ok4 || v1.Name != v2.Name || zero.Value != "0" || one.Value != "1" {
		return ""
	}
	return v1.Name
}

// paramNames are a function type's parameter names, in order ("" for an
// unnamed one).
func paramNames(ft *ast.FuncType) []string {
	var names []string
	for _, f := range ft.Params.List {
		if len(f.Names) == 0 {
			names = append(names, "")
		}
		for _, n := range f.Names {
			names = append(names, n.Name)
		}
	}
	return names
}

// uses counts the identifiers named name in n.
func uses(n ast.Node, name string) int {
	count := 0
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == name {
			count++
		}
		return true
	})
	return count
}
