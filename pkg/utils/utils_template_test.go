package utils

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"text/template"
)

func TestTemplateFiles(t *testing.T) {
	if _, err := ParseTemplate("{{"); err == nil {
		t.Fatal("expected template error")
	}
	tpl, err := ParseTemplate("package sample\nvar Value = {{.Value}}\n")
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "generated")
	if err := CreateGoFile(tpl, map[string]any{"Value": 42}, directory, "sample.go"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(directory, "sample.go")
	original, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), target, original, 0); err != nil {
		t.Fatal(err)
	}
	if err := CreateGoFile(tpl, map[string]any{"Value": 99}, directory, "sample.go"); err == nil {
		t.Fatal("overwrote existing file")
	}
	after, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("existing file changed")
	}
	if got := LineAt("first\nlast", 2); got != "last" {
		t.Fatal(got)
	}
	if got := UpperFirst("éclair"); got != "Éclair" {
		t.Fatal(got)
	}
	if got := LowerFirst("Éclair"); got != "éclair" {
		t.Fatal(got)
	}
}

func TestAddImport(t *testing.T) {
	for _, source := range []string{"package sample\n", "package sample\nimport \"io\"\nvar _ io.Reader\n"} {
		path := filepath.Join(t.TempDir(), "sample.go")
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := AddImport(path, "fmt"); err != nil {
				t.Fatal(err)
			}
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, spec := range file.Imports {
			if spec.Path.Value == `"fmt"` {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("added import %d times", count)
		}
	}
}

func TestAddInterfaceMethodToGroupedDeclaration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.go")
	source := "package sample\ntype (Record struct{}; Service interface { Embedded }; Embedded interface{})"
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if err := AddInterfaceMethod("Run", nil, nil, path); err != nil {
		t.Fatal(err)
	}
	if err := AddInterfaceMethod("Run", nil, nil, path); err == nil {
		t.Fatal("expected duplicate error")
	}
	if _, err := parser.ParseFile(token.NewFileSet(), path, nil, 0); err != nil {
		t.Fatal(err)
	}
}

func TestAddFuncParameter(t *testing.T) {
	for _, initializer := range []string{"&Service{}", "Service{}", "buildService()"} {
		source := "package sample\nfunc NewService() any { svc := " + initializer + "; return svc }"
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "", source, 0)
		if err != nil {
			t.Fatal(err)
		}
		AddFuncParameter(file, "NewService", "svc", "repository", "*repo.Repository")
		AddFuncParameter(file, "NewService", "svc", "repository", "*repo.Repository")
		var output bytes.Buffer
		if err := format.Node(&output, fset, file); err != nil {
			t.Fatal(err)
		}
		if _, err := parser.ParseFile(token.NewFileSet(), "", output.Bytes(), 0); err != nil {
			t.Fatalf("%s: %v", output.String(), err)
		}
		function := file.Decls[0].(*ast.FuncDecl)
		if len(function.Type.Params.List) != 1 {
			t.Fatal("duplicate parameter")
		}
		if initializer != "buildService()" && !strings.Contains(output.String(), "repository: repository") {
			t.Fatal(output.String())
		}
	}
}

func TestAppendInvalidTemplatePreservesFile(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "sample.go")
	original := []byte("package sample\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	tpl, err := ParseTemplate("func broken(")
	if err != nil {
		t.Fatal(err)
	}
	if err := AppendGoTemplate(tpl, nil, directory, "sample.go"); err == nil {
		t.Error("accepted invalid Go code")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, original) {
		t.Errorf("modified original file: %q, %v", after, err)
	}
}

func TestCreateGoFileConcurrent(t *testing.T) {
	directory := t.TempDir()
	var ready sync.WaitGroup
	ready.Add(2)
	tpl, err := template.New("sample").Funcs(template.FuncMap{"wait": func() int { ready.Done(); ready.Wait(); return 42 }}).Parse("package sample\nvar X = {{wait}}\n")
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { results <- CreateGoFile(tpl, nil, directory, "sample.go") }()
	}
	successes := 0
	for i := 0; i < 2; i++ {
		if err := <-results; err == nil {
			successes++
		} else if !os.IsExist(err) {
			t.Error(err)
		}
	}
	if successes != 1 {
		t.Fatalf("%d concurrent writers succeeded", successes)
	}
}

func TestGroupRouterUsesMethodAndPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "router.go")
	source := "package sample\nfunc registerUserRouter() { router.GET(\"item\",ctrl.Item) }"
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := AddGroupRoute(path, "user", "item", "POST"); err != nil {
			t.Fatal(err)
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	function := file.Decls[0].(*ast.FuncDecl)
	if len(function.Body.List) != 2 {
		t.Fatalf("expected GET and POST, got %d statements", len(function.Body.List))
	}
	call := function.Body.List[1].(*ast.ExprStmt).X.(*ast.CallExpr)
	if _, ok := call.Args[1].(*ast.SelectorExpr); !ok {
		t.Fatalf("invalid handler expression: %T", call.Args[1])
	}
}

func TestRouterMissingFunctionReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "router.go")
	if err := os.WriteFile(path, []byte("package sample\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := AddGroupRoute(path, "user", "item", "GET"); err == nil {
		t.Error("group router silently did nothing")
	}
	if err := AddRouteRegistration(path, "missing", "register", "router"); err == nil {
		t.Error("root router silently did nothing")
	}
}

func TestRPCServiceIdempotence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.proto")
	if err := os.WriteFile(path, []byte("service User {\n}\nservice UserExtra {\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := AddRPCMethod(path, "User", "Find"); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(data), "rpc Find("); count != 1 {
		t.Fatalf("RPC added %d times", count)
	}
	if err := AddRPCMethod(path, "Missing", "Find"); err == nil {
		t.Fatal("missing service silently ignored")
	}
}

func TestAddFuncParameterBeforeVariadic(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", "package sample\nfunc NewService(names ...string) any { svc := &Service{}; return svc }", 0)
	if err != nil {
		t.Fatal(err)
	}
	AddFuncParameter(file, "NewService", "svc", "repository", "*repo.Repository")
	var output bytes.Buffer
	if err := format.Node(&output, fset, file); err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "", output.Bytes(), 0); err != nil {
		t.Fatalf("generated invalid function: %s: %v", output.String(), err)
	}
}

func TestServiceDependenciesUpdateOnlyConstructedStruct(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.go")
	source := `package sample
	type Options struct{ enabled bool }
	type userService struct{}
	func NewUserService() *userService { service := &userService{}; return service }`
	if err := os.WriteFile(path, []byte(source), FileMode); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := AddRepoDependency(path, "user", "account"); err != nil {
			t.Fatal(err)
		}
		if err := AddCacheDependency(path, "user", "session"); err != nil {
			t.Fatal(err)
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	options := file.Scope.Lookup("Options").Decl.(*ast.TypeSpec).Type.(*ast.StructType)
	service := file.Scope.Lookup("userService").Decl.(*ast.TypeSpec).Type.(*ast.StructType)
	constructor := findFunction(file, "NewUserService")
	if options.Fields.NumFields() != 1 || service.Fields.NumFields() != 2 || constructor.Type.Params.NumFields() != 2 {
		t.Fatal("dependency edit changed the wrong declaration or duplicated a field")
	}
	literal := returnedComposite(constructor, "service")
	if literal == nil || len(literal.Elts) != 2 {
		t.Fatal("constructor initializer did not receive both dependencies")
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := AddRepoDependency(path, "missing", "account"); err == nil {
		t.Fatal("missing constructor was accepted")
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, current) {
		t.Fatalf("failed edit changed the source: %v", err)
	}
}

func TestAddRouteRegistrationDistinguishesArguments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "router.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc routes() { register(first) }"), FileMode); err != nil {
		t.Fatal(err)
	}
	for _, argument := range []string{"first", "second", "second"} {
		if err := AddRouteRegistration(path, "routes", "register", argument); err != nil {
			t.Fatal(err)
		}
	}
	content, err := os.ReadFile(path)
	if err != nil || strings.Count(string(content), "register(first)") != 1 || strings.Count(string(content), "register(second)") != 1 {
		t.Fatalf("router contents: %s, %v", content, err)
	}
}
