package utils

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
)

func ParseGoSource(src string, mode parser.Mode) (fileSet *token.FileSet, astFile *ast.File, err error) {
	// 创建文件集合
	fileSet = token.NewFileSet()
	// 解析源代码文件
	astFile, err = parser.ParseFile(fileSet, "", src, mode)
	return
}

func AddGroupRoute(filePath, service, apiName, method string) error {
	handler := SnakeToPascal(apiName)
	if !token.IsIdentifier(method) || !token.IsIdentifier(handler) {
		return errors.New("invalid route method or handler name")
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	name := "register" + SnakeToPascal(service) + "Router"
	function := findFunction(file, name)
	if function == nil || function.Body == nil {
		return fmt.Errorf("function %s with body not found", name)
	}
	for _, statement := range function.Body.List {
		expression, ok := statement.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := expression.X.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			continue
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != method {
			continue
		}
		receiver, ok := selector.X.(*ast.Ident)
		if !ok || receiver.Name != "router" {
			continue
		}
		literal, ok := call.Args[0].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			continue
		}
		path, err := strconv.Unquote(literal.Value)
		if err == nil && path == apiName {
			return nil
		}
	}
	function.Body.List = append(function.Body.List, &ast.ExprStmt{X: &ast.CallExpr{
		Fun: &ast.SelectorExpr{X: ast.NewIdent("router"), Sel: ast.NewIdent(method)},
		Args: []ast.Expr{
			&ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(apiName)},
			&ast.SelectorExpr{X: ast.NewIdent("ctrl"), Sel: ast.NewIdent(handler)},
		},
	}})
	return writeGoFile(filePath, fset, file)
}

func findFunction(file *ast.File, name string) *ast.FuncDecl {
	for _, declaration := range file.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok && function.Name.Name == name {
			return function
		}
	}
	return nil
}

func writeGoFile(path string, fset *token.FileSet, file *ast.File) error {
	var output bytes.Buffer
	if err := format.Node(&output, fset, file); err != nil {
		return err
	}
	formatted, err := format.Source(output.Bytes())
	if err != nil {
		return err
	}
	return os.WriteFile(path, formatted, FileMode)
}

func AddInterfaceMethod(api string, params, results []*ast.Field, filePath string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	var target *ast.InterfaceType
	ast.Inspect(file, func(node ast.Node) bool {
		if target != nil {
			return false
		}
		if iface, ok := node.(*ast.InterfaceType); ok {
			target = iface
			return false
		}
		return true
	})
	if target == nil {
		return errors.New("interface not found")
	}
	if target.Methods == nil {
		target.Methods = &ast.FieldList{}
	}
	for _, field := range target.Methods.List {
		for _, name := range field.Names {
			if name.Name == api {
				return errors.New("method already exists")
			}
		}
	}
	target.Methods.List = append(target.Methods.List, &ast.Field{
		Names: []*ast.Ident{ast.NewIdent(api)},
		Type:  &ast.FuncType{Params: &ast.FieldList{List: params}, Results: &ast.FieldList{List: results}},
	})
	return writeGoFile(filePath, fset, file)
}

func AddRouteRegistration(filePath, funcName, methodName, paramName string) error {
	method, err := parser.ParseExpr(methodName)
	if err != nil {
		return err
	}
	parameter, err := parser.ParseExpr(paramName)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	function := findFunction(file, funcName)
	if function == nil || function.Body == nil {
		return fmt.Errorf("function %s with body not found", funcName)
	}
	registration := &ast.CallExpr{Fun: method, Args: []ast.Expr{parameter}}
	var expected bytes.Buffer
	if err := format.Node(&expected, fset, registration); err != nil {
		return err
	}
	for _, statement := range function.Body.List {
		expression, ok := statement.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := expression.X.(*ast.CallExpr)
		if !ok {
			continue
		}
		var actual bytes.Buffer
		if err := format.Node(&actual, fset, call); err != nil {
			return err
		}
		if actual.String() == expected.String() {
			return nil
		}
	}
	function.Body.List = append(function.Body.List, &ast.ExprStmt{X: registration})
	return writeGoFile(filePath, fset, file)
}

func AddImport(filePath, importPath string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	quoted := strconv.Quote(importPath)
	for _, spec := range file.Imports {
		if spec.Path.Value == quoted {
			return nil
		}
	}
	spec := &ast.ImportSpec{Path: &ast.BasicLit{Kind: token.STRING, Value: quoted}}
	decl := &ast.GenDecl{Tok: token.IMPORT, Specs: []ast.Spec{spec}}
	file.Decls = append([]ast.Decl{decl}, file.Decls...)
	return writeGoFile(filePath, fset, file)
}

func ServiceAPIName(serviceName string, apiName string) (name string) {
	if strings.HasPrefix(apiName, serviceName) {
		name = apiName
		return
	}
	name = serviceName + "_" + apiName
	return
}

func AddRepoDependency(filePath string, service string, repo string) error {
	name := SnakeToPascal(repo)
	return addServiceDependency(filePath, service, LowerFirst(name)+"Repo", "repo."+name+"Repository")
}

func AddCacheDependency(filePath string, service string, model string) error {
	name := SnakeToPascal(model)
	return addServiceDependency(filePath, service, LowerFirst(name)+"Cache", "cache."+name+"Cache")
}

func addServiceDependency(filePath, service, fieldName, fieldType string) error {
	if !token.IsIdentifier(fieldName) {
		return fmt.Errorf("invalid dependency field %q", fieldName)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, nil, parser.ParseComments)
	if err != nil {
		return err
	}
	constructorName := "New" + SnakeToPascal(service) + "Service"
	constructor := findFunction(file, constructorName)
	if constructor == nil {
		return fmt.Errorf("constructor %s not found", constructorName)
	}
	literal := returnedComposite(constructor, "")
	if literal == nil {
		return fmt.Errorf("constructor %s does not return a supported service initializer", constructorName)
	}
	typeName, ok := literal.Type.(*ast.Ident)
	if !ok {
		return fmt.Errorf("constructor %s must initialize a local struct", constructorName)
	}
	object := file.Scope.Lookup(typeName.Name)
	if object == nil {
		return fmt.Errorf("service struct %s not found in %s", typeName.Name, filePath)
	}
	declaration, ok := object.Decl.(*ast.TypeSpec)
	if !ok {
		return fmt.Errorf("service %s is not a type declaration", typeName.Name)
	}
	if _, ok := declaration.Type.(*ast.StructType); !ok {
		return fmt.Errorf("service %s is not a struct", typeName.Name)
	}
	for _, field := range literal.Elts {
		if _, ok := field.(*ast.KeyValueExpr); !ok {
			return fmt.Errorf("constructor %s must initialize fields by name", constructorName)
		}
	}
	addStructField(declaration, fieldName, fieldType)
	addFuncParameter(constructor, fieldName, fieldType)
	addCompositeField(literal, fieldName)
	return writeGoFile(filePath, fset, file)
}
