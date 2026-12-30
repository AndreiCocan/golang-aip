// Package filtering provides a streaming lexer, recursive-descent parser,
// immutable abstract syntax tree (AST), canonical formatter, schema validator,
// type checker, compiled [*Filter] IR, and in-memory evaluator for structured
// list filter expressions.
//
// Parsed AST nodes, [*Schema], and compiled [*Filter] values are immutable,
// safe for concurrent read access, and safe to inspect on nil receivers.
// Runtime parse, limit, and semantic validation failures return structured
// [*aipstatus.Error] values with [aipstatus.CodeInvalidArgument] whose internal
// cause matches the exported Err* sentinels via [errors.Is]. Invalid option or
// schema configurations return plain errors wrapping [ErrInvalidOption] or
// [ErrInvalidSchema].
package filtering

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

const (
	// DefaultErrorDomain is the default [aipstatus.ErrorInfo] domain attached to validation errors.
	DefaultErrorDomain = "github.com/AndreiCocan/golang-aip/filtering"
	// DefaultMaxLength is the default maximum filter byte length accepted by [Parse].
	DefaultMaxLength = 4096
	// DefaultMaxDepth is the default maximum nesting and dotted-segment depth accepted by [Parse].
	DefaultMaxDepth = 32
	// DefaultMaxNodes is the default maximum number of AST nodes allocated by [Parse].
	DefaultMaxNodes = 256

	// ReasonInvalidUTF8 is the [aipstatus.ErrorInfo] reason used when input contains invalid UTF-8.
	ReasonInvalidUTF8 = "FILTER_INVALID_UTF8"
	// ReasonInvalidSyntax is the [aipstatus.ErrorInfo] reason used when input violates filter syntax rules.
	ReasonInvalidSyntax = "FILTER_INVALID_SYNTAX"
	// ReasonTooLong is the [aipstatus.ErrorInfo] reason used when input exceeds the configured length limit.
	ReasonTooLong = "FILTER_TOO_LONG"
	// ReasonTooDeep is the [aipstatus.ErrorInfo] reason used when nesting or traversal depth exceeds the configured limit.
	ReasonTooDeep = "FILTER_TOO_DEEP"
	// ReasonTooManyNodes is the [aipstatus.ErrorInfo] reason used when allocated AST nodes exceed the configured limit.
	ReasonTooManyNodes = "FILTER_TOO_MANY_NODES"
)

var (
	// ErrInvalidOption reports that a configuration option is invalid.
	ErrInvalidOption = errors.New("filtering: invalid option")

	// ErrInvalidUTF8 reports that filter input contains invalid UTF-8 byte sequences.
	ErrInvalidUTF8 = errors.New("filtering: invalid UTF-8")
	// ErrInvalidSyntax reports that filter input violates lexical or grammatical syntax rules.
	ErrInvalidSyntax = errors.New("filtering: invalid filter syntax")
	// ErrTooLong reports that filter input exceeds the configured maximum byte length.
	ErrTooLong = errors.New("filtering: filter exceeds maximum length")
	// ErrTooDeep reports that filter nesting or dotted-segment traversal exceeds the configured maximum depth.
	ErrTooDeep = errors.New("filtering: filter exceeds maximum depth")
	// ErrTooManyNodes reports that parsing the filter requires more AST nodes than the configured limit.
	ErrTooManyNodes = errors.New("filtering: filter exceeds maximum node count")
)

// ParseOptions configures syntax parsing, schema checking, complexity limits,
// and structured validation error metadata for [Parse], [MustParse],
// [Schema.Parse], [Schema.MustParse], [Schema.Check], and [Schema.MustCheck].
//
// The zero value applies all default limits ([DefaultMaxLength],
// [DefaultMaxDepth], [DefaultMaxNodes], and [DefaultMaxClauses]) and attaches
// [DefaultErrorDomain] without a field violation. Passing negative limit values,
// invalid Field or ErrorDomain values, or more than one ParseOptions struct
// fails with [ErrInvalidOption].
type ParseOptions struct {
	// MaxLength overrides the maximum input byte length when positive.
	MaxLength int
	// MaxDepth overrides the maximum nesting and dotted-segment depth when positive.
	MaxDepth int
	// MaxNodes overrides the maximum number of allocated AST nodes when positive.
	MaxNodes int
	// MaxClauses overrides the maximum number of checked leaf clauses when positive.
	MaxClauses int
	// Source supplies the original filter input to [Schema.Check] so semantic
	// errors include line, column, and byte offset metadata.
	Source string
	// Field attaches an [aipstatus.BadRequest] field violation to validation
	// errors when non-empty. Must be valid UTF-8 and non-whitespace.
	Field string
	// ErrorDomain overrides [DefaultErrorDomain] on validation errors when
	// non-empty. Must consist of printable non-whitespace ASCII characters.
	ErrorDomain string
}

type errorConfig struct {
	domain string
	field  string
}

func (c errorConfig) effectiveDomain() string {
	if c.domain != "" {
		return c.domain
	}
	return DefaultErrorDomain
}

func (c errorConfig) newError(reason string, cause error, message string, metadata map[string]string) error {
	info := aipstatus.ErrorInfo{
		Reason:   reason,
		Domain:   c.effectiveDomain(),
		Metadata: metadata,
	}
	if c.field == "" {
		return aipstatus.MustNew(
			aipstatus.CodeInvalidArgument,
			message,
			info,
			aipstatus.Options{Cause: cause},
		)
	}
	return aipstatus.MustNew(
		aipstatus.CodeInvalidArgument,
		message,
		info,
		aipstatus.Options{
			Cause: cause,
			Details: []aipstatus.Detail{
				aipstatus.BadRequest{
					FieldViolations: []aipstatus.FieldViolation{
						{
							Field:       c.field,
							Description: message,
							Reason:      reason,
						},
					},
				},
			},
		},
	)
}

func applyFieldOption(c *errorConfig, field string) error {
	if !utf8.ValidString(field) || strings.TrimSpace(field) == "" {
		return fmt.Errorf("%w: field must be non-empty valid UTF-8", ErrInvalidOption)
	}
	c.field = field
	return nil
}

func applyDomainOption(c *errorConfig, domain string) error {
	if !isValidErrorDomain(domain) {
		return fmt.Errorf("%w: error domain must be non-empty printable non-whitespace ASCII", ErrInvalidOption)
	}
	c.domain = domain
	return nil
}

func isValidErrorDomain(domain string) bool {
	if domain == "" {
		return false
	}
	for i := range len(domain) {
		b := domain[i]
		if b <= 0x20 || b >= 0x7f {
			return false
		}
	}
	return true
}

type parseConfig struct {
	errCfg    errorConfig
	maxLength int
	maxDepth  int
	maxNodes  int
}

func defaultParseConfig() parseConfig {
	return parseConfig{
		maxLength: DefaultMaxLength,
		maxDepth:  DefaultMaxDepth,
		maxNodes:  DefaultMaxNodes,
	}
}

func buildParseOptions(opts []ParseOptions) (parseConfig, checkConfig, error) {
	if len(opts) > 1 {
		return parseConfig{}, checkConfig{}, fmt.Errorf("%w: at most one ParseOptions may be provided", ErrInvalidOption)
	}
	pCfg := defaultParseConfig()
	cCfg := defaultCheckConfig()
	if len(opts) == 0 {
		return pCfg, cCfg, nil
	}
	o := opts[0]
	if o.MaxLength < 0 {
		return parseConfig{}, checkConfig{}, fmt.Errorf("%w: max length must not be negative, got %d", ErrInvalidOption, o.MaxLength)
	}
	if o.MaxLength > 0 {
		pCfg.maxLength = o.MaxLength
	}
	if o.MaxDepth < 0 {
		return parseConfig{}, checkConfig{}, fmt.Errorf("%w: max depth must not be negative, got %d", ErrInvalidOption, o.MaxDepth)
	}
	if o.MaxDepth > 0 {
		pCfg.maxDepth = o.MaxDepth
	}
	if o.MaxNodes < 0 {
		return parseConfig{}, checkConfig{}, fmt.Errorf("%w: max nodes must not be negative, got %d", ErrInvalidOption, o.MaxNodes)
	}
	if o.MaxNodes > 0 {
		pCfg.maxNodes = o.MaxNodes
	}
	if o.MaxClauses < 0 {
		return parseConfig{}, checkConfig{}, fmt.Errorf("%w: max clauses must not be negative, got %d", ErrInvalidOption, o.MaxClauses)
	}
	if o.MaxClauses > 0 {
		cCfg.maxClauses = o.MaxClauses
	}
	if o.Field != "" {
		if err := applyFieldOption(&pCfg.errCfg, o.Field); err != nil {
			return parseConfig{}, checkConfig{}, err
		}
	}
	if o.ErrorDomain != "" {
		if err := applyDomainOption(&pCfg.errCfg, o.ErrorDomain); err != nil {
			return parseConfig{}, checkConfig{}, err
		}
	}
	cCfg.errCfg = pCfg.errCfg
	if o.Source != "" {
		cCfg.source = o.Source
		cCfg.hasSource = true
	}
	return pCfg, cCfg, nil
}

// Parse parses input into an immutable AST. Empty or whitespace-only inputs are
// valid and return (nil, nil).
//
// Operator precedence from lowest to highest is: explicit conjunction ("AND"),
// implicit whitespace sequence, disjunction ("OR"), unary negation ("NOT " or
// "-"), and simple expressions (restrictions and parenthesized composites).
//
// Passing invalid options or more than one [ParseOptions] returns a plain error
// wrapping [ErrInvalidOption]. Byte length is checked before UTF-8 validation.
// Runtime failures return an [*aipstatus.Error] with
// [aipstatus.CodeInvalidArgument] whose cause matches [ErrTooLong],
// [ErrInvalidUTF8], [ErrInvalidSyntax], [ErrTooDeep], or [ErrTooManyNodes].
// Positional failures include "offset", "line", and "column" metadata in
// [aipstatus.ErrorInfo].
func Parse(input string, opts ...ParseOptions) (Expr, error) {
	cfg, _, err := buildParseOptions(opts)
	if err != nil {
		return nil, err
	}
	return parseWithConfig(input, cfg)
}

func parseWithConfig(input string, cfg parseConfig) (Expr, error) {
	if len(input) > cfg.maxLength {
		return nil, cfg.errCfg.newError(
			ReasonTooLong,
			ErrTooLong,
			fmt.Sprintf("filter length %d exceeds maximum length of %d", len(input), cfg.maxLength),
			map[string]string{
				"length":     strconv.Itoa(len(input)),
				"max_length": strconv.Itoa(cfg.maxLength),
			},
		)
	}
	if !utf8.ValidString(input) {
		return nil, cfg.errCfg.newError(
			ReasonInvalidUTF8,
			ErrInvalidUTF8,
			"filter must be valid UTF-8",
			nil,
		)
	}

	p := parser{
		input:    input,
		lex:      newLexer(input),
		errCfg:   cfg.errCfg,
		maxDepth: cfg.maxDepth,
		maxNodes: cfg.maxNodes,
	}

	cur, err := p.current()
	if err != nil {
		return nil, err
	}
	if cur.kind == tokEOF {
		return nil, nil //nolint:nilnil // Empty filter input validly produces a nil expression.
	}

	expr, err := p.parseExpression()
	if err != nil {
		return nil, err
	}

	cur, err = p.current()
	if err != nil {
		return nil, err
	}
	if cur.kind != tokEOF {
		return nil, p.syntaxError(cur.span.Start, fmt.Sprintf("unexpected token %q", cur.value))
	}
	return expr, nil
}

// MustParse calls [Parse] and panics with the returned error if parsing fails.
func MustParse(input string, opts ...ParseOptions) Expr {
	expr, err := Parse(input, opts...)
	if err != nil {
		panic(err)
	}
	return expr
}

type parser struct {
	input    string
	lex      lexer
	errCfg   errorConfig
	maxDepth int
	maxNodes int
	depth    int
	nodes    int
	cur      token
	hasCur   bool
	next     token
	hasNext  bool
}

func (p *parser) current() (token, error) {
	if !p.hasCur {
		tok, lerr := p.lex.nextToken()
		if lerr.msg != "" {
			return token{}, p.syntaxError(lerr.offset, lerr.msg)
		}
		p.cur = tok
		p.hasCur = true
	}
	return p.cur, nil
}

func (p *parser) peek() (token, error) {
	if _, err := p.current(); err != nil {
		return token{}, err
	}
	if !p.hasNext {
		tok, lerr := p.lex.nextToken()
		if lerr.msg != "" {
			return token{}, p.syntaxError(lerr.offset, lerr.msg)
		}
		p.next = tok
		p.hasNext = true
	}
	return p.next, nil
}

func (p *parser) advance() (token, error) {
	tok, err := p.current()
	if err != nil {
		return token{}, err
	}
	if p.hasNext {
		p.cur = p.next
		p.hasNext = false
	} else {
		p.hasCur = false
	}
	return tok, nil
}

func (p *parser) syntaxError(offset int, message string) error {
	pos := PositionAt(p.input, offset)
	return p.errCfg.newError(
		ReasonInvalidSyntax,
		ErrInvalidSyntax,
		fmt.Sprintf("%s at line %d, column %d", message, pos.Line, pos.Column),
		map[string]string{
			"offset": strconv.Itoa(pos.Offset),
			"line":   strconv.Itoa(pos.Line),
			"column": strconv.Itoa(pos.Column),
		},
	)
}

func (p *parser) tooDeepError(offset int) error {
	pos := PositionAt(p.input, offset)
	return p.errCfg.newError(
		ReasonTooDeep,
		ErrTooDeep,
		fmt.Sprintf("filter exceeds maximum depth of %d", p.maxDepth),
		map[string]string{
			"max_depth": strconv.Itoa(p.maxDepth),
			"offset":    strconv.Itoa(pos.Offset),
			"line":      strconv.Itoa(pos.Line),
			"column":    strconv.Itoa(pos.Column),
		},
	)
}

func (p *parser) tooManyNodesError(offset int) error {
	pos := PositionAt(p.input, offset)
	return p.errCfg.newError(
		ReasonTooManyNodes,
		ErrTooManyNodes,
		fmt.Sprintf("filter exceeds maximum node count of %d", p.maxNodes),
		map[string]string{
			"max_nodes": strconv.Itoa(p.maxNodes),
			"offset":    strconv.Itoa(pos.Offset),
			"line":      strconv.Itoa(pos.Line),
			"column":    strconv.Itoa(pos.Column),
		},
	)
}

func (p *parser) enterDepth(offset int) error {
	p.depth++
	if p.depth > p.maxDepth {
		p.depth--
		return p.tooDeepError(offset)
	}
	return nil
}

func (p *parser) leaveDepth() {
	p.depth--
}

func (p *parser) allocNode(offset int) error {
	p.nodes++
	if p.nodes > p.maxNodes {
		return p.tooManyNodesError(offset)
	}
	return nil
}

func (p *parser) isKeywordCallStart() (bool, error) {
	next, err := p.peek()
	if err != nil {
		return false, err
	}
	return !next.spaceBefore && (next.kind == tokLParen || next.kind == tokDot), nil
}

func (p *parser) isAndOperator() (bool, error) {
	cur, err := p.current()
	if err != nil {
		return false, err
	}
	if cur.kind != tokAnd || !cur.spaceBefore {
		return false, nil
	}
	isCall, err := p.isKeywordCallStart()
	if err != nil {
		return false, err
	}
	return !isCall, nil
}

func (p *parser) isOrOperator() (bool, error) {
	cur, err := p.current()
	if err != nil {
		return false, err
	}
	if cur.kind != tokOr || !cur.spaceBefore {
		return false, nil
	}
	isCall, err := p.isKeywordCallStart()
	if err != nil {
		return false, err
	}
	return !isCall, nil
}

func (p *parser) continuesSequence() (bool, error) {
	cur, err := p.current()
	if err != nil {
		return false, err
	}
	if !cur.spaceBefore {
		return false, nil
	}
	switch cur.kind {
	case tokEOF, tokRParen, tokComma:
		return false, nil
	case tokAnd, tokOr:
		return p.isKeywordCallStart()
	default:
		return true, nil
	}
}

func (p *parser) parseExpression() (Expr, error) {
	first, err := p.parseSequence()
	if err != nil {
		return nil, err
	}
	var node *AndExpr
	for {
		isAnd, err := p.isAndOperator()
		if err != nil {
			return nil, err
		}
		if !isAnd {
			break
		}
		andTok, err := p.advance()
		if err != nil {
			return nil, err
		}
		cur, err := p.current()
		if err != nil {
			return nil, err
		}
		if cur.kind == tokEOF {
			return nil, p.syntaxError(andTok.span.End, "expected expression after AND")
		}
		if !cur.spaceBefore {
			return nil, p.syntaxError(cur.span.Start, "expected whitespace after AND")
		}
		next, err := p.parseSequence()
		if err != nil {
			return nil, err
		}
		if node == nil {
			if err := p.allocNode(first.Span().Start); err != nil {
				return nil, err
			}
			node = &AndExpr{}
			node.appendTerm(first)
		}
		node.appendTerm(next)
	}
	if node == nil {
		return first, nil
	}
	node.span = Span{Start: first.Span().Start, End: node.lastSpan().End}
	return node, nil
}

func (p *parser) parseSequence() (Expr, error) {
	first, err := p.parseFactor()
	if err != nil {
		return nil, err
	}
	var node *SequenceExpr
	for {
		cont, err := p.continuesSequence()
		if err != nil {
			return nil, err
		}
		if !cont {
			break
		}
		next, err := p.parseFactor()
		if err != nil {
			return nil, err
		}
		if node == nil {
			if err := p.allocNode(first.Span().Start); err != nil {
				return nil, err
			}
			node = &SequenceExpr{}
			node.appendTerm(first)
		}
		node.appendTerm(next)
	}
	if node == nil {
		return first, nil
	}
	node.span = Span{Start: first.Span().Start, End: node.lastSpan().End}
	return node, nil
}

func (p *parser) parseFactor() (Expr, error) {
	first, err := p.parseTerm()
	if err != nil {
		return nil, err
	}
	var node *OrExpr
	for {
		isOr, err := p.isOrOperator()
		if err != nil {
			return nil, err
		}
		if !isOr {
			break
		}
		orTok, err := p.advance()
		if err != nil {
			return nil, err
		}
		cur, err := p.current()
		if err != nil {
			return nil, err
		}
		if cur.kind == tokEOF {
			return nil, p.syntaxError(orTok.span.End, "expected expression after OR")
		}
		if !cur.spaceBefore {
			return nil, p.syntaxError(cur.span.Start, "expected whitespace after OR")
		}
		next, err := p.parseTerm()
		if err != nil {
			return nil, err
		}
		if node == nil {
			if err := p.allocNode(first.Span().Start); err != nil {
				return nil, err
			}
			node = &OrExpr{}
			node.appendTerm(first)
		}
		node.appendTerm(next)
	}
	if node == nil {
		return first, nil
	}
	node.span = Span{Start: first.Span().Start, End: node.lastSpan().End}
	return node, nil
}

func (p *parser) parseTerm() (Expr, error) {
	cur, err := p.current()
	if err != nil {
		return nil, err
	}
	if cur.kind == tokNot {
		next, err := p.peek()
		if err != nil {
			return nil, err
		}
		if next.kind == tokEOF {
			return nil, p.syntaxError(cur.span.End, "expected expression after NOT")
		}
		if next.spaceBefore {
			return p.parseNegation(NegationNot)
		}
	}
	if cur.kind == tokMinus {
		return p.parseNegation(NegationMinus)
	}
	return p.parseSimple()
}

func (p *parser) parseNegation(op NegationOp) (Expr, error) {
	opTok, err := p.advance()
	if err != nil {
		return nil, err
	}
	next, err := p.current()
	if err != nil {
		return nil, err
	}
	if next.kind == tokEOF {
		return nil, p.syntaxError(opTok.span.End, fmt.Sprintf("expected expression after %s", op))
	}
	if op == NegationMinus && next.spaceBefore {
		return nil, p.syntaxError(next.span.Start, "unexpected whitespace after '-'")
	}
	if err := p.enterDepth(opTok.span.Start); err != nil {
		return nil, err
	}
	inner, err := p.parseSimple()
	p.leaveDepth()
	if err != nil {
		return nil, err
	}
	if err := p.allocNode(opTok.span.Start); err != nil {
		return nil, err
	}
	return &NotExpr{
		span: Span{Start: opTok.span.Start, End: inner.Span().End},
		op:   op,
		expr: inner,
	}, nil
}

func (p *parser) parseSimple() (Expr, error) {
	cur, err := p.current()
	if err != nil {
		return nil, err
	}
	if cur.kind == tokLParen {
		return p.parseComposite()
	}
	return p.parseRestriction()
}

func (p *parser) parseComposite() (*CompositeExpr, error) {
	lparen, err := p.advance()
	if err != nil {
		return nil, err
	}
	if err := p.enterDepth(lparen.span.Start); err != nil {
		return nil, err
	}
	cur, err := p.current()
	if err != nil {
		p.leaveDepth()
		return nil, err
	}
	if cur.kind == tokRParen {
		p.leaveDepth()
		return nil, p.syntaxError(cur.span.Start, "empty parenthesized expression")
	}
	inner, err := p.parseExpression()
	if err != nil {
		p.leaveDepth()
		return nil, err
	}
	rparen, err := p.current()
	if err != nil {
		p.leaveDepth()
		return nil, err
	}
	if rparen.kind != tokRParen {
		p.leaveDepth()
		return nil, p.syntaxError(rparen.span.Start, "expected ')'")
	}
	if _, err := p.advance(); err != nil {
		p.leaveDepth()
		return nil, err
	}
	p.leaveDepth()
	if err := p.allocNode(lparen.span.Start); err != nil {
		return nil, err
	}
	return &CompositeExpr{
		span: Span{Start: lparen.span.Start, End: rparen.span.End},
		expr: inner,
	}, nil
}

func (p *parser) parseRestriction() (*RestrictionExpr, error) {
	comp, err := p.parseComparable()
	if err != nil {
		return nil, err
	}
	cur, err := p.current()
	if err != nil {
		return nil, err
	}
	op, ok := cur.kind.comparator()
	if !ok {
		if err := p.allocNode(comp.Span().Start); err != nil {
			return nil, err
		}
		return &RestrictionExpr{
			span:       comp.Span(),
			comparable: comp,
		}, nil
	}
	if _, err := p.advance(); err != nil {
		return nil, err
	}
	arg, err := p.parseArg()
	if err != nil {
		return nil, err
	}
	if err := p.allocNode(comp.Span().Start); err != nil {
		return nil, err
	}
	return &RestrictionExpr{
		span:       Span{Start: comp.Span().Start, End: arg.Span().End},
		comparable: comp,
		comparator: op,
		arg:        arg,
	}, nil
}

func (p *parser) parseArg() (Arg, error) {
	cur, err := p.current()
	if err != nil {
		return nil, err
	}
	if cur.kind == tokLParen {
		return p.parseComposite()
	}
	if cur.kind == tokMinus {
		return p.parseNegativeMember()
	}
	return p.parseComparable()
}

type segmentList struct {
	inline      [2]Segment
	extra       []Segment
	count       int
	firstString Span
	hasString   bool
}

func (s *segmentList) append(seg Segment) {
	if seg.kind == SegmentString && !s.hasString {
		s.hasString = true
		s.firstString = seg.span
	}
	if s.count < len(s.inline) {
		s.inline[s.count] = seg
	} else {
		s.extra = append(s.extra, seg)
	}
	s.count++
}

func (s *segmentList) span() Span {
	if s.count > len(s.inline) {
		return Span{Start: s.inline[0].span.Start, End: s.extra[len(s.extra)-1].span.End}
	}
	return Span{Start: s.inline[0].span.Start, End: s.inline[s.count-1].span.End}
}

func tokenSegment(tok token) (Segment, bool) {
	switch tok.kind {
	case tokText:
		return Segment{kind: SegmentText, value: tok.value, span: tok.span}, true
	case tokString:
		return Segment{kind: SegmentString, value: tok.value, span: tok.span}, true
	case tokAnd, tokOr, tokNot:
		return Segment{kind: SegmentKeyword, value: tok.value, span: tok.span}, true
	default:
		return Segment{}, false
	}
}

func (p *parser) parseDotSegments(segs *segmentList) error {
	for {
		cur, err := p.current()
		if err != nil {
			return err
		}
		if cur.kind != tokDot || cur.spaceBefore {
			return nil
		}
		dotTok, err := p.advance()
		if err != nil {
			return err
		}
		next, err := p.current()
		if err != nil {
			return err
		}
		if next.spaceBefore {
			return p.syntaxError(next.span.Start, "unexpected whitespace after '.'")
		}
		seg, ok := tokenSegment(next)
		if !ok {
			return p.syntaxError(dotTok.span.End, "expected field name after '.'")
		}
		if _, err := p.advance(); err != nil {
			return err
		}
		if segs.count+1 > p.maxDepth {
			return p.tooDeepError(seg.span.Start)
		}
		segs.append(seg)
	}
}

func (p *parser) parseNegativeMember() (*MemberExpr, error) {
	minusTok, err := p.advance()
	if err != nil {
		return nil, err
	}
	next, err := p.current()
	if err != nil {
		return nil, err
	}
	if next.kind != tokText || next.spaceBefore {
		return nil, p.syntaxError(minusTok.span.Start, "expected literal immediately after '-'")
	}
	if _, err := p.advance(); err != nil {
		return nil, err
	}
	firstSpan := Span{Start: minusTok.span.Start, End: next.span.End}
	var segs segmentList
	segs.append(Segment{
		kind:  SegmentText,
		value: p.input[firstSpan.Start:firstSpan.End],
		span:  firstSpan,
	})
	if err := p.parseDotSegments(&segs); err != nil {
		return nil, err
	}
	cur, err := p.current()
	if err != nil {
		return nil, err
	}
	if cur.kind == tokLParen && !cur.spaceBefore {
		return nil, p.syntaxError(minusTok.span.Start, "cannot negate function call in argument position")
	}
	if err := p.allocNode(firstSpan.Start); err != nil {
		return nil, err
	}
	return &MemberExpr{
		span:   segs.span(),
		inline: segs.inline,
		extra:  segs.extra,
		count:  segs.count,
	}, nil
}

func (p *parser) parseComparable() (Comparable, error) {
	cur, err := p.current()
	if err != nil {
		return nil, err
	}
	firstSeg, ok := tokenSegment(cur)
	if !ok {
		if cur.kind == tokEOF {
			return nil, p.syntaxError(cur.span.Start, "unexpected end of filter")
		}
		return nil, p.syntaxError(cur.span.Start, fmt.Sprintf("unexpected token %q", cur.value))
	}
	if _, err := p.advance(); err != nil {
		return nil, err
	}

	var segs segmentList
	segs.append(firstSeg)
	if err := p.parseDotSegments(&segs); err != nil {
		return nil, err
	}

	cur, err = p.current()
	if err != nil {
		return nil, err
	}
	if cur.kind == tokLParen && !cur.spaceBefore {
		if segs.hasString {
			return nil, p.syntaxError(segs.firstString.Start, "function name cannot contain quoted string")
		}
		return p.parseCallArgs(&segs)
	}

	if firstSeg.kind == SegmentKeyword {
		return nil, p.syntaxError(firstSeg.span.Start, fmt.Sprintf("keyword %q cannot be used as a field or value without quotes", firstSeg.value))
	}
	if err := p.allocNode(firstSeg.span.Start); err != nil {
		return nil, err
	}
	return &MemberExpr{
		span:   segs.span(),
		inline: segs.inline,
		extra:  segs.extra,
		count:  segs.count,
	}, nil
}

func (p *parser) parseCallArgs(segs *segmentList) (*CallExpr, error) {
	lparen, err := p.advance()
	if err != nil {
		return nil, err
	}
	if err := p.allocNode(segs.inline[0].span.Start); err != nil {
		return nil, err
	}
	if err := p.enterDepth(lparen.span.Start); err != nil {
		return nil, err
	}
	call := &CallExpr{
		nameInline: segs.inline,
		nameExtra:  segs.extra,
		nameCount:  segs.count,
	}

	cur, err := p.current()
	if err != nil {
		p.leaveDepth()
		return nil, err
	}
	if cur.kind != tokRParen {
		for {
			arg, err := p.parseArg()
			if err != nil {
				p.leaveDepth()
				return nil, err
			}
			call.appendArg(arg)
			cur, err = p.current()
			if err != nil {
				p.leaveDepth()
				return nil, err
			}
			if cur.kind != tokComma {
				break
			}
			if _, err := p.advance(); err != nil {
				p.leaveDepth()
				return nil, err
			}
		}
	}

	if cur.kind != tokRParen {
		p.leaveDepth()
		return nil, p.syntaxError(cur.span.Start, "expected ')' or ',' in function call")
	}
	rparen, err := p.advance()
	p.leaveDepth()
	if err != nil {
		return nil, err
	}
	call.span = Span{Start: segs.inline[0].span.Start, End: rparen.span.End}
	return call, nil
}
