package expr

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Evaluate replaces every ${{ <expression> }} in template with its evaluated
// string value and returns the result. Non-string values are converted with
// fmt.Sprintf("%v").
func Evaluate(template string, ctx *EvalContext) (string, error) {
	var sb strings.Builder
	s := template
	for {
		start := strings.Index(s, "${{")
		if start == -1 {
			sb.WriteString(s)
			break
		}
		sb.WriteString(s[:start])
		rest := s[start+3:]
		end := strings.Index(rest, "}}")
		if end == -1 {
			// No closing }}: treat remainder as literal text.
			sb.WriteString("${{")
			sb.WriteString(rest)
			break
		}
		inner := strings.TrimSpace(rest[:end])
		val, err := evalExpr(inner, ctx)
		if err != nil {
			return "", fmt.Errorf("expr: evaluating %q: %w", inner, err)
		}
		sb.WriteString(valueToString(val))
		s = rest[end+2:]
	}
	return sb.String(), nil
}

// EvaluateBool evaluates an if-condition expression and returns a bool.
// It strips surrounding ${{ }} if present, then applies default status
// wrapping before evaluation.
func EvaluateBool(expr string, ctx *EvalContext) (bool, error) {
	e := strings.TrimSpace(expr)
	if strings.HasPrefix(e, "${{") && strings.HasSuffix(e, "}}") {
		e = strings.TrimSpace(e[3 : len(e)-2])
	}
	e = wrapWithDefaultStatus(e)
	val, err := evalExpr(e, ctx)
	if err != nil {
		return false, fmt.Errorf("expr: evaluating bool %q: %w", e, err)
	}
	return valueToBool(val), nil
}

// wrapWithDefaultStatus wraps expr with "success() && (<expr>)" when no
// status function is present, mirroring GitHub Actions behaviour for if:
// conditions.
func wrapWithDefaultStatus(expr string) string {
	for _, fn := range []string{"success()", "failure()", "always()", "cancelled()"} {
		if strings.Contains(expr, fn) {
			return expr
		}
	}
	return "success() && (" + expr + ")"
}

// ---- recursive-descent parser/evaluator ----

type parser struct {
	src []rune
	pos int
	ctx *EvalContext
}

func evalExpr(src string, ctx *EvalContext) (interface{}, error) {
	p := &parser{src: []rune(src), ctx: ctx}
	val, err := p.parseOrExpr()
	if err != nil {
		return nil, err
	}
	p.skipWhitespace()
	if p.pos < len(p.src) {
		return nil, fmt.Errorf("unexpected token at position %d: %q", p.pos, string(p.src[p.pos:]))
	}
	return val, nil
}

func (p *parser) peek() (rune, bool) {
	if p.pos >= len(p.src) {
		return 0, false
	}
	return p.src[p.pos], true
}

func (p *parser) consume() rune {
	ch := p.src[p.pos]
	p.pos++
	return ch
}

func (p *parser) skipWhitespace() {
	for p.pos < len(p.src) && unicode.IsSpace(p.src[p.pos]) {
		p.pos++
	}
}

func (p *parser) matchStr(s string) bool {
	runes := []rune(s)
	if p.pos+len(runes) > len(p.src) {
		return false
	}
	for i, r := range runes {
		if p.src[p.pos+i] != r {
			return false
		}
	}
	p.pos += len(runes)
	return true
}

// parseOrExpr parses: and_expr ('||' and_expr)*
func (p *parser) parseOrExpr() (interface{}, error) {
	left, err := p.parseAndExpr()
	if err != nil {
		return nil, err
	}
	for {
		p.skipWhitespace()
		if !p.matchStr("||") {
			break
		}
		right, err := p.parseAndExpr()
		if err != nil {
			return nil, err
		}
		left = valueToBool(left) || valueToBool(right)
	}
	return left, nil
}

// parseAndExpr parses: not_expr ('&&' not_expr)*
func (p *parser) parseAndExpr() (interface{}, error) {
	left, err := p.parseNotExpr()
	if err != nil {
		return nil, err
	}
	for {
		p.skipWhitespace()
		if !p.matchStr("&&") {
			break
		}
		right, err := p.parseNotExpr()
		if err != nil {
			return nil, err
		}
		left = valueToBool(left) && valueToBool(right)
	}
	return left, nil
}

// parseNotExpr parses: '!' not_expr | compare_expr
func (p *parser) parseNotExpr() (interface{}, error) {
	p.skipWhitespace()
	ch, ok := p.peek()
	if ok && ch == '!' {
		// Make sure it's not !=
		if p.pos+1 < len(p.src) && p.src[p.pos+1] == '=' {
			return p.parseCompareExpr()
		}
		p.consume()
		val, err := p.parseNotExpr()
		if err != nil {
			return nil, err
		}
		return !valueToBool(val), nil
	}
	return p.parseCompareExpr()
}

// parseCompareExpr parses: primary (op primary)?
func (p *parser) parseCompareExpr() (interface{}, error) {
	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	p.skipWhitespace()
	op := p.peekOp()
	if op == "" {
		return left, nil
	}
	p.pos += len([]rune(op))
	right, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	return applyOp(op, left, right)
}

func (p *parser) peekOp() string {
	for _, op := range []string{"==", "!=", "<=", ">=", "<", ">"} {
		runes := []rune(op)
		if p.pos+len(runes) > len(p.src) {
			continue
		}
		match := true
		for i, r := range runes {
			if p.src[p.pos+i] != r {
				match = false
				break
			}
		}
		if match {
			return op
		}
	}
	return ""
}

// parsePrimary parses a literal, context access, function call, or parenthesised expression.
func (p *parser) parsePrimary() (interface{}, error) {
	p.skipWhitespace()
	ch, ok := p.peek()
	if !ok {
		return nil, fmt.Errorf("unexpected end of expression")
	}

	// Parenthesised expression
	if ch == '(' {
		p.consume()
		val, err := p.parseOrExpr()
		if err != nil {
			return nil, err
		}
		p.skipWhitespace()
		if !p.matchStr(")") {
			return nil, fmt.Errorf("expected closing ')'")
		}
		return val, nil
	}

	// String literal
	if ch == '\'' || ch == '"' {
		return p.parseStringLiteral()
	}

	// Number literal (may start with digit or minus-digit)
	if unicode.IsDigit(ch) || (ch == '-' && p.pos+1 < len(p.src) && unicode.IsDigit(p.src[p.pos+1])) {
		return p.parseNumberLiteral()
	}

	// Identifier: keyword, boolean, null, function call, or context access
	if unicode.IsLetter(ch) || ch == '_' {
		return p.parseIdentOrCall()
	}

	return nil, fmt.Errorf("unexpected character %q at position %d", string(ch), p.pos)
}

func (p *parser) parseStringLiteral() (interface{}, error) {
	quote := p.consume()
	var sb strings.Builder
	for {
		ch, ok := p.peek()
		if !ok {
			return nil, fmt.Errorf("unterminated string literal")
		}
		p.consume()
		if ch == quote {
			break
		}
		if ch == '\\' {
			esc, ok2 := p.peek()
			if !ok2 {
				return nil, fmt.Errorf("unterminated escape sequence")
			}
			p.consume()
			switch esc {
			case 'n':
				sb.WriteRune('\n')
			case 't':
				sb.WriteRune('\t')
			case '\\', '\'', '"':
				sb.WriteRune(esc)
			default:
				sb.WriteRune('\\')
				sb.WriteRune(esc)
			}
			continue
		}
		sb.WriteRune(ch)
	}
	return sb.String(), nil
}

func (p *parser) parseNumberLiteral() (interface{}, error) {
	start := p.pos
	if p.src[p.pos] == '-' {
		p.pos++
	}
	for p.pos < len(p.src) && (unicode.IsDigit(p.src[p.pos]) || p.src[p.pos] == '.') {
		p.pos++
	}
	raw := string(p.src[start:p.pos])
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid number %q", raw)
	}
	return f, nil
}

func (p *parser) parseIdentOrCall() (interface{}, error) {
	name := p.readIdent()

	// Keywords
	switch name {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}

	p.skipWhitespace()

	// Function call
	if ch, ok := p.peek(); ok && ch == '(' {
		p.consume()
		var args []interface{}
		p.skipWhitespace()
		if ch2, ok2 := p.peek(); !ok2 || ch2 != ')' {
			for {
				arg, err := p.parseOrExpr()
				if err != nil {
					return nil, err
				}
				args = append(args, arg)
				p.skipWhitespace()
				if !p.matchStr(",") {
					break
				}
			}
		}
		p.skipWhitespace()
		if !p.matchStr(")") {
			return nil, fmt.Errorf("expected ')' after function arguments")
		}
		return callFunction(name, args, p.ctx)
	}

	// Context access: name may be a dotted path like github.ref or steps.id.outputs.x
	return p.resolveContext(name)
}

func (p *parser) readIdent() string {
	start := p.pos
	for p.pos < len(p.src) {
		ch := p.src[p.pos]
		if unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == '_' || ch == '-' {
			p.pos++
		} else {
			break
		}
	}
	return string(p.src[start:p.pos])
}

// resolveContext resolves a dotted/bracket context path starting with root.
func (p *parser) resolveContext(root string) (interface{}, error) {
	// Collect the full dotted path segments, handling bracket access too.
	segments := []string{root}
	for {
		p.skipWhitespace()
		ch, ok := p.peek()
		if !ok {
			break
		}
		if ch == '.' {
			p.consume()
			seg := p.readIdent()
			if seg == "" {
				return nil, fmt.Errorf("expected identifier after '.'")
			}
			segments = append(segments, seg)
		} else if ch == '[' {
			p.consume()
			val, err := p.parseOrExpr()
			if err != nil {
				return nil, err
			}
			p.skipWhitespace()
			if !p.matchStr("]") {
				return nil, fmt.Errorf("expected ']'")
			}
			segments = append(segments, valueToString(val))
		} else {
			break
		}
	}

	return lookupContext(segments, p.ctx)
}

// lookupContext resolves a segment path against EvalContext.
func lookupContext(segments []string, ctx *EvalContext) (interface{}, error) {
	if len(segments) == 0 {
		return nil, fmt.Errorf("empty context path")
	}
	root := segments[0]
	rest := segments[1:]

	switch root {
	case "env":
		if len(rest) != 1 {
			return nil, fmt.Errorf("env access requires exactly one key, got %v", rest)
		}
		if ctx.Env == nil {
			return "", nil
		}
		return ctx.Env[rest[0]], nil

	case "steps":
		// steps.<id>.outputs.<key>  |  steps.<id>.conclusion  |  steps.<id>.outcome
		if len(rest) < 2 {
			return nil, fmt.Errorf("steps access requires at least steps.<id>.<field>")
		}
		id := rest[0]
		field := rest[1]
		if ctx.Steps == nil {
			return "", nil
		}
		step, ok := ctx.Steps[id]
		if !ok {
			return "", nil
		}
		switch field {
		case "conclusion":
			return step.Conclusion, nil
		case "outcome":
			return step.Outcome, nil
		case "outputs":
			if len(rest) < 3 {
				return nil, fmt.Errorf("steps.%s.outputs requires a key", id)
			}
			if step.Outputs == nil {
				return "", nil
			}
			return step.Outputs[rest[2]], nil
		default:
			return nil, fmt.Errorf("unknown step field %q", field)
		}

	case "needs":
		// needs.<id>.outputs.<key>  |  needs.<id>.result
		if len(rest) < 2 {
			return nil, fmt.Errorf("needs access requires at least needs.<id>.<field>")
		}
		id := rest[0]
		field := rest[1]
		if ctx.Needs == nil {
			return "", nil
		}
		need, ok := ctx.Needs[id]
		if !ok {
			return "", nil
		}
		switch field {
		case "result":
			return need.Result, nil
		case "outputs":
			if len(rest) < 3 {
				return nil, fmt.Errorf("needs.%s.outputs requires a key", id)
			}
			if need.Outputs == nil {
				return "", nil
			}
			return need.Outputs[rest[2]], nil
		default:
			return nil, fmt.Errorf("unknown need field %q", field)
		}

	case "github":
		if len(rest) != 1 {
			return nil, fmt.Errorf("github access requires exactly one key, got %v", rest)
		}
		if ctx.Github == nil {
			return "", nil
		}
		return ctx.Github[rest[0]], nil

	case "runner":
		if len(rest) != 1 {
			return nil, fmt.Errorf("runner access requires exactly one key, got %v", rest)
		}
		if ctx.Runner == nil {
			return "", nil
		}
		return ctx.Runner[rest[0]], nil

	case "inputs":
		if len(rest) != 1 {
			return nil, fmt.Errorf("inputs access requires exactly one key, got %v", rest)
		}
		if ctx.Inputs == nil {
			return "", nil
		}
		return ctx.Inputs[rest[0]], nil

	case "secrets":
		if len(rest) != 1 {
			return nil, fmt.Errorf("secrets access requires exactly one key, got %v", rest)
		}
		if ctx.Secrets == nil {
			return "", nil
		}
		return ctx.Secrets[rest[0]], nil

	case "matrix":
		if len(rest) != 1 {
			return nil, fmt.Errorf("matrix access requires exactly one key, got %v", rest)
		}
		if ctx.Matrix == nil {
			return "", nil
		}
		return ctx.Matrix[rest[0]], nil

	default:
		// Unknown root: return empty string rather than error to be lenient.
		return "", nil
	}
}

// applyOp evaluates a comparison operator between two values.
func applyOp(op string, left, right interface{}) (interface{}, error) {
	switch op {
	case "==":
		return valueToString(left) == valueToString(right), nil
	case "!=":
		return valueToString(left) != valueToString(right), nil
	case "<", "<=", ">", ">=":
		lf, lok := toFloat(left)
		rf, rok := toFloat(right)
		if !lok || !rok {
			return false, fmt.Errorf("operator %s requires numeric operands", op)
		}
		switch op {
		case "<":
			return lf < rf, nil
		case "<=":
			return lf <= rf, nil
		case ">":
			return lf > rf, nil
		case ">=":
			return lf >= rf, nil
		}
	}
	return nil, fmt.Errorf("unknown operator %q", op)
}

// ---- value helpers ----

func valueToString(v interface{}) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func valueToBool(v interface{}) bool {
	if v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t != "" && t != "false" && t != "0"
	case float64:
		return t != 0
	default:
		return true
	}
}

func toFloat(v interface{}) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case string:
		f, err := strconv.ParseFloat(t, 64)
		return f, err == nil
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}
