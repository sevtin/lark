package obj

import "go/ast"

type FieldType string

const (
	FieldTypeString      FieldType = "string"
	FieldTypeInt64       FieldType = "int64"
	FieldTypeObject      FieldType = "Object"
	FieldTypeObjectArray FieldType = "ObjectArray"
	FieldTypeError       FieldType = "error"
)

type MethodField struct {
	Name     string
	Type     FieldType
	Selector Selector
}

func NewMethodField(name string, rType FieldType, args ...string) *MethodField {
	m := &MethodField{
		Name: name,
		Type: rType,
	}
	if len(args) == 2 {
		m.Selector = Selector{
			X:   args[0],
			Sel: args[1],
		}
	}
	return m
}

func (m *MethodField) ToAstField() *ast.Field {
	switch m.Type {
	case FieldTypeObject:
		return &ast.Field{
			Names: []*ast.Ident{ast.NewIdent(m.Name)},
			Type: &ast.SelectorExpr{
				X:   &ast.Ident{Name: m.Selector.X},
				Sel: &ast.Ident{Name: m.Selector.Sel},
			},
		}
	case FieldTypeObjectArray:
		return &ast.Field{
			Names: []*ast.Ident{ast.NewIdent(m.Name)},
			Type: &ast.ArrayType{
				Elt: &ast.StarExpr{X: &ast.SelectorExpr{X: &ast.Ident{Name: m.Selector.X}, Sel: &ast.Ident{Name: m.Selector.Sel}}},
			},
		}
	default:
		return &ast.Field{
			Names: []*ast.Ident{ast.NewIdent(m.Name)},
			Type:  &ast.Ident{Name: string(m.Type)},
		}
	}
}

type Selector struct {
	X   string
	Sel string
}

func RepoQueryParam() (list []*ast.Field) {
	r1 := NewMethodField("q", FieldTypeObject, "*entity", "MysqlQuery")
	list = []*ast.Field{r1.ToAstField()}
	return
}

func RepoUpdateParam() (list []*ast.Field) {
	r1 := NewMethodField("u", FieldTypeObject, "*entity", "MysqlUpdate")
	list = []*ast.Field{r1.ToAstField()}
	return
}

func RepoQueryPageResult(pdo string, serviceName string) (list []*ast.Field) {
	r1 := NewMethodField("list", FieldTypeObjectArray, "pdo"+"_"+serviceName, pdo)
	r2 := NewMethodField("total", FieldTypeInt64)
	r3 := NewMethodField("err", FieldTypeError)
	list = []*ast.Field{r1.ToAstField(), r2.ToAstField(), r3.ToAstField()}
	return
}

func RepoQueryResult(pdo string, serviceName string) (list []*ast.Field) {
	r1 := NewMethodField("result", FieldTypeObject, "*pdo"+"_"+serviceName, pdo)
	r2 := NewMethodField("err", FieldTypeError)
	list = []*ast.Field{r1.ToAstField(), r2.ToAstField()}
	return
}

func ApiParam(pkg string, api string) (list []*ast.Field) {
	r1 := NewMethodField("req", FieldTypeObject, "*"+pkg, api+"Req")
	list = []*ast.Field{r1.ToAstField()}
	return
}

func CtrlApiParam(svc string, api string) (list []*ast.Field) {
	r1 := NewMethodField("req", FieldTypeObject, "*"+"dto_"+svc, api+"Req")
	list = []*ast.Field{r1.ToAstField()}
	return
}

func ApiResponse() (list []*ast.Field) {
	r1 := NewMethodField("resp", FieldTypeObject, "*xhttp", "Resp")
	list = []*ast.Field{r1.ToAstField()}
	return
}

func ReturnError() (list []*ast.Field) {
	r1 := NewMethodField("err", FieldTypeError)
	list = []*ast.Field{r1.ToAstField()}
	return
}

func GrpcApiParam(svc string, api string) (list []*ast.Field) {
	r1 := NewMethodField("ctx", FieldTypeObject, "context", "Context")
	r2 := NewMethodField("req", FieldTypeObject, "*pb_"+svc, api+"Req")
	list = []*ast.Field{r1.ToAstField(), r2.ToAstField()}
	return
}

func GrpcResult(svc string, api string) (list []*ast.Field) {
	r1 := NewMethodField("resp", FieldTypeObject, "*pb_"+svc, api+"Resp")
	r2 := NewMethodField("err", FieldTypeError)
	list = []*ast.Field{r1.ToAstField(), r2.ToAstField()}
	return
}

func GrpcClientParam(svc string, api string) (list []*ast.Field) {
	r1 := NewMethodField("req", FieldTypeObject, "*pb_"+svc, api+"Req")
	list = []*ast.Field{r1.ToAstField()}
	return
}

func GrpcClientResult(svc string, api string) (list []*ast.Field) {
	r1 := NewMethodField("resp", FieldTypeObject, "*pb_"+svc, api+"Resp")
	list = []*ast.Field{r1.ToAstField()}
	return
}
