package domain

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// FieldType is the type of a request field declared by a template.
type FieldType string

const (
	FieldString  FieldType = "string"
	FieldNumber  FieldType = "number"
	FieldMoney   FieldType = "money" // integer minor units in the template's currency
	FieldEnum    FieldType = "enum"
	FieldBoolean FieldType = "boolean"
)

// FieldDecl declares one request field.
type FieldDecl struct {
	Name        string    `json:"name"`
	Label       string    `json:"label"`
	Type        FieldType `json:"type"`
	Required    bool      `json:"required"`
	Description string    `json:"description,omitempty"`
	Options     []string  `json:"options,omitempty"`
}

// Values are normalised request field values: string, float64 (number), int64 (money), or bool.
type Values map[string]any

var fieldNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func validateFieldDecls(decls []FieldDecl, e *errs) {
	seen := map[string]bool{}
	for i, d := range decls {
		p := fmt.Sprintf("fields[%d]", i)
		if !fieldNameRE.MatchString(d.Name) {
			e.add(p+".name", "invalid", "field name must be snake_case letters, digits and underscores")
		} else if seen[d.Name] {
			e.add(p+".name", "duplicate", "field %q is declared twice", d.Name)
		}
		seen[d.Name] = true
		if strings.TrimSpace(d.Label) == "" {
			e.add(p+".label", "required", "label is required")
		}
		switch d.Type {
		case FieldString, FieldNumber, FieldMoney, FieldBoolean:
			if len(d.Options) > 0 {
				e.add(p+".options", "invalid", "options are only allowed on enum fields")
			}
		case FieldEnum:
			if len(d.Options) == 0 {
				e.add(p+".options", "required", "enum fields need at least one option")
			}
		default:
			e.add(p+".type", "invalid", "type must be one of string, number, money, enum, boolean")
		}
	}
}

// ValidateValues checks raw request field values against their declarations and returns them
// normalised. Unknown fields are rejected and required fields must be present.
func ValidateValues(decls []FieldDecl, raw map[string]any) (Values, error) {
	var e errs
	out := Values{}
	byName := map[string]FieldDecl{}
	for _, d := range decls {
		byName[d.Name] = d
	}
	for name := range raw {
		if _, ok := byName[name]; !ok {
			e.add("fields."+name, "unknown_field", "field %q is not declared by this workflow", name)
		}
	}
	for _, d := range decls {
		p := "fields." + d.Name
		v, ok := raw[d.Name]
		if !ok || v == nil {
			if d.Required {
				e.add(p, "required", "%s is required", d.Label)
			}
			continue
		}
		nv, err := normalizeValue(d, v)
		if err != nil {
			e.add(p, "invalid", "%s %s", d.Label, err)
			continue
		}
		out[d.Name] = nv
	}
	slices.SortFunc(e, func(a, b FieldError) int { return strings.Compare(a.Path, b.Path) })
	if err := e.err(); err != nil {
		return nil, err
	}
	return out, nil
}

func normalizeValue(d FieldDecl, v any) (any, error) {
	switch d.Type {
	case FieldString:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("must be a string")
		}
		if strings.TrimSpace(s) == "" && d.Required {
			return nil, fmt.Errorf("must not be empty")
		}
		return s, nil
	case FieldNumber:
		f, ok := toFloat(v)
		if !ok {
			return nil, fmt.Errorf("must be a number")
		}
		return f, nil
	case FieldMoney:
		f, ok := toFloat(v)
		if !ok || f != math.Trunc(f) {
			return nil, fmt.Errorf("must be a whole number of minor units (e.g. cents)")
		}
		if f < 0 {
			return nil, fmt.Errorf("must not be negative")
		}
		return int64(f), nil
	case FieldEnum:
		s, ok := v.(string)
		if !ok || !slices.Contains(d.Options, s) {
			return nil, fmt.Errorf("must be one of %s", strings.Join(d.Options, ", "))
		}
		return s, nil
	case FieldBoolean:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("must be true or false")
		}
		return b, nil
	}
	return nil, fmt.Errorf("has an unknown type")
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		return 0, false
	}
	return 0, false
}

// FormatMoney renders minor units as a currency amount, e.g. 1000000 USD -> "$10,000.00".
func FormatMoney(minor int64, currency string) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	s := fmt.Sprintf("%s.%02d", b.String(), minor%100)
	if currency == "USD" {
		s = "$" + s
	} else {
		s = s + " " + currency
	}
	if neg {
		s = "-" + s
	}
	return s
}
