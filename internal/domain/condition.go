package domain

import (
	"fmt"
	"slices"
	"strings"
)

// Condition is a JSON expression tree. Exactly one form is set: All, Any, Not, or a comparison
// (Field, Op, Value).
type Condition struct {
	All   []Condition `json:"all,omitempty"`
	Any   []Condition `json:"any,omitempty"`
	Not   *Condition  `json:"not,omitempty"`
	Field string      `json:"field,omitempty"`
	Op    string      `json:"op,omitempty"`
	Value any         `json:"value,omitempty"`
}

var (
	allOps      = []string{"eq", "ne", "gt", "gte", "lt", "lte", "in"}
	orderingOps = []string{"gt", "gte", "lt", "lte"}
	opSymbols   = map[string]string{"eq": "=", "ne": "≠", "gt": ">", "gte": "≥", "lt": "<", "lte": "≤", "in": "in"}
)

func (c Condition) forms() int {
	n := 0
	if c.All != nil {
		n++
	}
	if c.Any != nil {
		n++
	}
	if c.Not != nil {
		n++
	}
	if c.Field != "" || c.Op != "" || c.Value != nil {
		n++
	}
	return n
}

// ValidateCondition checks a condition is well formed against the declared fields.
func ValidateCondition(c Condition, decls []FieldDecl) error {
	var e errs
	validateCondition(c, decls, "condition", &e)
	return e.err()
}

func validateCondition(c Condition, decls []FieldDecl, path string, e *errs) {
	if c.forms() != 1 {
		e.add(path, "invalid", "a condition must have exactly one of all, any, not, or field/op/value")
		return
	}
	switch {
	case c.All != nil || c.Any != nil:
		list, key := c.All, "all"
		if c.Any != nil {
			list, key = c.Any, "any"
		}
		if len(list) == 0 {
			e.add(joinPath(path, key), "invalid", "%s needs at least one condition", key)
		}
		for i, sub := range list {
			validateCondition(sub, decls, fmt.Sprintf("%s.%s[%d]", path, key, i), e)
		}
	case c.Not != nil:
		validateCondition(*c.Not, decls, path+".not", e)
	default:
		validateComparison(c, decls, path, e)
	}
}

func validateComparison(c Condition, decls []FieldDecl, path string, e *errs) {
	i := slices.IndexFunc(decls, func(d FieldDecl) bool { return d.Name == c.Field })
	if i < 0 {
		e.add(path+".field", "unknown_field", "field %q is not declared", c.Field)
		return
	}
	d := decls[i]
	if !slices.Contains(allOps, c.Op) {
		e.add(path+".op", "invalid", "op must be one of %s", strings.Join(allOps, ", "))
		return
	}
	if slices.Contains(orderingOps, c.Op) && d.Type != FieldNumber && d.Type != FieldMoney {
		e.add(path+".op", "type_mismatch", "%s only applies to number and money fields", c.Op)
		return
	}
	if c.Op == "in" {
		list, ok := c.Value.([]any)
		if !ok || len(list) == 0 {
			e.add(path+".value", "invalid", "in needs a non-empty list of values")
			return
		}
		for j, v := range list {
			if _, err := normalizeValue(d, v); err != nil {
				e.add(fmt.Sprintf("%s.value[%d]", path, j), "type_mismatch", "value %s", err)
			}
		}
		return
	}
	if c.Value == nil {
		e.add(path+".value", "required", "value is required")
		return
	}
	if _, err := normalizeValue(d, c.Value); err != nil {
		e.add(path+".value", "type_mismatch", "value %s", err)
	}
}

// Evaluate reports whether the condition holds for the given values. A comparison against a
// field the request omitted is false.
func (c Condition) Evaluate(values Values) bool {
	switch {
	case c.All != nil:
		for _, sub := range c.All {
			if !sub.Evaluate(values) {
				return false
			}
		}
		return true
	case c.Any != nil:
		for _, sub := range c.Any {
			if sub.Evaluate(values) {
				return true
			}
		}
		return false
	case c.Not != nil:
		return !c.Not.Evaluate(values)
	}
	v, ok := values[c.Field]
	if !ok {
		return false
	}
	switch c.Op {
	case "eq":
		return equal(v, c.Value)
	case "ne":
		return !equal(v, c.Value)
	case "in":
		list, _ := c.Value.([]any)
		return slices.ContainsFunc(list, func(x any) bool { return equal(v, x) })
	}
	a, aok := toFloat(v)
	b, bok := toFloat(c.Value)
	if !aok || !bok {
		return false
	}
	switch c.Op {
	case "gt":
		return a > b
	case "gte":
		return a >= b
	case "lt":
		return a < b
	case "lte":
		return a <= b
	}
	return false
}

func equal(a, b any) bool {
	if fa, ok := toFloat(a); ok {
		fb, ok := toFloat(b)
		return ok && fa == fb
	}
	return a == b
}

// Render describes the condition in words, e.g. "amount > $10,000.00 and category in hardware, software".
func (c Condition) Render(decls []FieldDecl, currency string) string {
	return c.render(decls, currency, false)
}

func (c Condition) render(decls []FieldDecl, currency string, nested bool) string {
	join := func(list []Condition, word string) string {
		parts := make([]string, len(list))
		for i, sub := range list {
			parts[i] = sub.render(decls, currency, true)
		}
		s := strings.Join(parts, " "+word+" ")
		if nested && len(list) > 1 {
			s = "(" + s + ")"
		}
		return s
	}
	switch {
	case c.All != nil:
		return join(c.All, "and")
	case c.Any != nil:
		return join(c.Any, "or")
	case c.Not != nil:
		return "not " + c.Not.render(decls, currency, true)
	}
	label, typ := c.Field, FieldType("")
	if i := slices.IndexFunc(decls, func(d FieldDecl) bool { return d.Name == c.Field }); i >= 0 {
		label, typ = decls[i].Label, decls[i].Type
	}
	format := func(v any) string {
		if typ == FieldMoney {
			if f, ok := toFloat(v); ok {
				return FormatMoney(int64(f), currency)
			}
		}
		return fmt.Sprint(v)
	}
	value := format(c.Value)
	if list, ok := c.Value.([]any); ok {
		parts := make([]string, len(list))
		for i, v := range list {
			parts[i] = format(v)
		}
		value = strings.Join(parts, ", ")
	}
	return fmt.Sprintf("%s %s %s", label, opSymbols[c.Op], value)
}
