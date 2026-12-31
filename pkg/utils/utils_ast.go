package utils

import (
	"go/ast"
	"go/parser"
	"go/token"
)

func getReturnStmt(funcDecl *ast.FuncDecl) *ast.ReturnStmt {
	if funcDecl.Body == nil {
		return nil
	}
	for _, stmt := range funcDecl.Body.List {
		if returnStmt, ok := stmt.(*ast.ReturnStmt); ok {
			return returnStmt
		}
	}
	return nil
}

func returnedComposite(constructor *ast.FuncDecl, variable string) *ast.CompositeLit {
	result := getReturnStmt(constructor)
	if result == nil {
		return nil
	}
	for _, value := range result.Results {
		if literal := compositeLiteral(value); literal != nil {
			return literal
		}
		ident, ok := value.(*ast.Ident)
		if !ok || (variable != "" && ident.Name != variable) || ident.Obj == nil {
			continue
		}
		assignment, ok := ident.Obj.Decl.(*ast.AssignStmt)
		if !ok || len(assignment.Lhs) != len(assignment.Rhs) {
			continue
		}
		for i, target := range assignment.Lhs {
			if name, ok := target.(*ast.Ident); ok && name.Name == ident.Name {
				return compositeLiteral(assignment.Rhs[i])
			}
		}
	}
	return nil
}

func compositeLiteral(value ast.Expr) *ast.CompositeLit {
	value = ast.Unparen(value)
	if pointer, ok := value.(*ast.UnaryExpr); ok && pointer.Op == token.AND {
		value = ast.Unparen(pointer.X)
	}
	literal, _ := value.(*ast.CompositeLit)
	return literal
}

func addCompositeField(literal *ast.CompositeLit, name string) {
	for _, element := range literal.Elts {
		field, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := field.Key.(*ast.Ident); ok && key.Name == name {
			return
		}
	}
	literal.Elts = append(literal.Elts, &ast.KeyValueExpr{Key: ast.NewIdent(name), Value: ast.NewIdent(name)})
}

func addFuncParameter(funcDecl *ast.FuncDecl, paramName, paramType string) {
	if funcDecl.Type.Params == nil {
		funcDecl.Type.Params = &ast.FieldList{}
	}
	for _, f := range funcDecl.Type.Params.List {
		for _, name := range f.Names {
			if name.Name == paramName {
				return
			}
		}
	}
	typeExpr, err := parser.ParseExpr(paramType)
	if err != nil {
		return
	}
	// 构造新的参数
	newParam := &ast.Field{
		Names: []*ast.Ident{ast.NewIdent(paramName)},
		Type:  typeExpr,
	}
	// 将新参数添加到函数参数列表末尾
	parameters := funcDecl.Type.Params.List
	position := len(parameters)
	if position > 0 {
		if _, variadic := parameters[position-1].Type.(*ast.Ellipsis); variadic {
			position--
		}
	}
	parameters = append(parameters, nil)
	copy(parameters[position+1:], parameters[position:])
	parameters[position] = newParam
	funcDecl.Type.Params.List = parameters
}

// addStructField 用于为结构体添加新的字段
func addStructField(structType *ast.TypeSpec, fieldName, fieldType string) {
	typeExpr, err := parser.ParseExpr(fieldType)
	if err != nil {
		return
	}
	// 构造新的字段
	newField := &ast.Field{
		Names: []*ast.Ident{ast.NewIdent(fieldName)},
		Type:  typeExpr,
	}
	switch t := structType.Type.(type) {
	case *ast.StructType:
		if t.Fields == nil {
			t.Fields = &ast.FieldList{}
		}
		for _, f := range t.Fields.List {
			for _, name := range f.Names {
				if name.Name == fieldName {
					return
				}
			}
		}
		t.Fields.List = append(t.Fields.List, newField)
	}
}

func AddStructField(astFile *ast.File, fieldName string, fieldType string) {
	ast.Inspect(astFile, func(node ast.Node) bool {
		switch t := node.(type) {
		case *ast.TypeSpec:
			addStructField(t, fieldName, fieldType)
			return false
		}
		return true
	})
}

func AddFuncParameter(astFile *ast.File, funcName string, identName string, paramName string, paramType string) {
	ast.Inspect(astFile, func(node ast.Node) bool {
		switch t := node.(type) {
		case *ast.FuncDecl:
			if t.Name.Name == funcName {
				addFuncParameter(t, paramName, paramType)
				if literal := returnedComposite(t, identName); literal != nil {
					addCompositeField(literal, paramName)
				}
			}
		}
		return true
	})
}
