package parser

import "fmt"

type Node interface {
	Span() Span
}

func nodeSpan(n Node) Span {
	if n == nil {
		return nullSpan()
	}
	return n.Span()
}

type Query struct {
	Source *Ident
	Stages []Stage
}

type Stage interface {
	Node
	stage()
}

type WhereStage struct {
	Pipe      Span
	Keyword   Span
	Predicate Expr
}

func (s *WhereStage) stage() {}

func (s *WhereStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, nodeSpan(s.Predicate))
}

type SearchStage struct {
	Pipe    Span
	Keyword Span
	Term    Expr
}

func (s *SearchStage) stage() {}

func (s *SearchStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, nodeSpan(s.Term))
}

type Expr interface {
	Node
	expr()
}

type Ident struct {
	Name     string
	NameSpan Span
	Quoted   bool
}

func (id *Ident) expr() {}

func (id *Ident) Span() Span {
	return id.NameSpan
}

type Param struct {
	Name     string
	NameSpan Span
}

func (p *Param) expr() {}

func (p *Param) Span() Span {
	return p.NameSpan
}

func (p *Param) Misplaced() *Error {
	return &Error{Span: p.NameSpan, Message: fmt.Sprintf("$%s only goes in a where, compared with ==, !=, =~, !~, contains or startswith, or in search $%s", p.Name, p.Name)}
}

type LiteralKind int

const (
	StringLiteral LiteralKind = iota + 1
	NumberLiteral
	BoolLiteral
	TimespanLiteral
	DateTimeLiteral
)

type BasicLit struct {
	ValueSpan Span
	Kind      LiteralKind
	Value     string
}

func (l *BasicLit) expr() {}

func (l *BasicLit) Span() Span {
	return l.ValueSpan
}

type BinaryExpr struct {
	X      Expr
	OpSpan Span
	Op     TokenKind
	Y      Expr
}

func (e *BinaryExpr) expr() {}

func (e *BinaryExpr) Span() Span {
	return unionSpans(nodeSpan(e.X), e.OpSpan, nodeSpan(e.Y))
}

type UnaryExpr struct {
	OpSpan Span
	Op     TokenKind
	X      Expr
}

func (e *UnaryExpr) expr() {}

func (e *UnaryExpr) Span() Span {
	return unionSpans(e.OpSpan, nodeSpan(e.X))
}

type ParenExpr struct {
	Lparen Span
	X      Expr
	Rparen Span
}

func (e *ParenExpr) expr() {}

func (e *ParenExpr) Span() Span {
	return unionSpans(e.Lparen, nodeSpan(e.X), e.Rparen)
}

type CallExpr struct {
	Func   *Ident
	Lparen Span
	Args   []Expr
	Rparen Span
}

func (e *CallExpr) expr() {}

func (e *CallExpr) Span() Span {
	return unionSpans(e.Func.Span(), e.Lparen, e.Rparen)
}

type MemberExpr struct {
	X    Expr
	Dot  Span
	Name *Ident
}

func (e *MemberExpr) expr() {}

func (e *MemberExpr) Span() Span {
	return unionSpans(nodeSpan(e.X), e.Dot, e.Name.Span())
}

func (e *MemberExpr) Accessor() Span {
	return unionSpans(e.Dot, e.Name.Span())
}

type IndexExpr struct {
	X      Expr
	Lbrack Span
	Index  Expr
	Rbrack Span
}

func (e *IndexExpr) expr() {}

func (e *IndexExpr) Span() Span {
	return unionSpans(nodeSpan(e.X), e.Lbrack, e.Rbrack)
}

func (e *IndexExpr) Accessor() Span {
	return unionSpans(e.Lbrack, e.Rbrack)
}

type ListExpr struct {
	Lparen Span
	Elems  []Expr
	Rparen Span
}

func (e *ListExpr) expr() {}

func (e *ListExpr) Span() Span {
	return unionSpans(e.Lparen, e.Rparen)
}

type NamedExpr struct {
	Name *Ident
	X    Expr
}

func (e *NamedExpr) Span() Span {
	if e.Name == nil {
		return nodeSpan(e.X)
	}
	return unionSpans(e.Name.Span(), nodeSpan(e.X))
}

func namedSpan(exprs []*NamedExpr) Span {
	if len(exprs) == 0 {
		return nullSpan()
	}
	return unionSpans(exprs[0].Span(), exprs[len(exprs)-1].Span())
}

type ProjectStage struct {
	Pipe    Span
	Keyword Span
	Columns []*NamedExpr
}

func (s *ProjectStage) stage() {}

func (s *ProjectStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, namedSpan(s.Columns))
}

type ExtendStage struct {
	Pipe    Span
	Keyword Span
	Columns []*NamedExpr
}

func (s *ExtendStage) stage() {}

func (s *ExtendStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, namedSpan(s.Columns))
}

type SummarizeStage struct {
	Pipe       Span
	Keyword    Span
	Aggregates []*NamedExpr
	By         []*NamedExpr
}

func (s *SummarizeStage) stage() {}

func (s *SummarizeStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, namedSpan(s.Aggregates), namedSpan(s.By))
}

type SortKey struct {
	X       Expr
	Asc     bool
	Nulls   string
	EndSpan Span
}

func (k *SortKey) Span() Span {
	return unionSpans(nodeSpan(k.X), k.EndSpan)
}

type SortStage struct {
	Pipe    Span
	Keyword Span
	Keys    []*SortKey
}

func (s *SortStage) stage() {}

func (s *SortStage) Span() Span {
	span := unionSpans(s.Pipe, s.Keyword)
	if len(s.Keys) > 0 {
		span = unionSpans(span, s.Keys[len(s.Keys)-1].Span())
	}
	return span
}

type TakeStage struct {
	Pipe    Span
	Keyword Span
	Count   *BasicLit
}

func (s *TakeStage) stage() {}

func (s *TakeStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, nodeSpan(s.Count))
}

type TopStage struct {
	Pipe    Span
	Keyword Span
	Count   *BasicLit
	Key     *SortKey
}

func (s *TopStage) stage() {}

func (s *TopStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, s.Key.Span())
}

type CountStage struct {
	Pipe    Span
	Keyword Span
}

func (s *CountStage) stage() {}

func (s *CountStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword)
}

type DistinctStage struct {
	Pipe    Span
	Keyword Span
	Columns []*NamedExpr
}

func (s *DistinctStage) stage() {}

func (s *DistinctStage) Span() Span {
	return unionSpans(s.Pipe, s.Keyword, namedSpan(s.Columns))
}
