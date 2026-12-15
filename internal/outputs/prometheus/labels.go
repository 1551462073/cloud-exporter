package prometheus

import (
	"encoding/json"
	"slices"
	"strings"
)

func promLabels(labels, dimensions string) (map[string]string, error) {
	var m, d map[string]string
	if e := json.Unmarshal([]byte(labels), &m); e != nil {
		return nil, e
	}
	if e := json.Unmarshal([]byte(dimensions), &d); e != nil {
		return nil, e
	}
	if m == nil && len(d) != 0 {
		m = make(map[string]string, len(d))
	}
	for k, v := range d {
		m[dimKey(k)] = v
	}
	return m, nil
}

func dimKey(s string) string {
	var b strings.Builder
	b.WriteString("dim_")
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteByte(c)
		} else {
			const hex = "0123456789abcdef"
			b.WriteByte('_')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

var escapeLabel = strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\"", "\\\"")

type textField struct{ name, pair string }

func textFields(raw string, dimensions bool) ([]textField, error) {
	var values map[string]string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, err
	}
	fields := make([]textField, 0, len(values))
	for k, v := range values {
		if dimensions {
			k = dimKey(k)
		}
		fields = append(fields, textField{k, k + "=\"" + escapeLabel.Replace(v) + "\""})
	}
	slices.SortFunc(fields, func(a, b textField) int { return strings.Compare(a.name, b.name) })
	return fields, nil
}

// Adjacent series often share all target labels. Keep just the last parsed set
// for this scrape. Dimensions and sample values still come from the current row.
type scrapeLabelEncoder struct {
	raw  string
	base []textField
}

func (enc *scrapeLabelEncoder) fields(labels, dimensions string) (string, error) {
	if enc.base == nil || enc.raw != labels {
		fields, err := textFields(labels, false)
		if err != nil {
			return "", err
		}
		enc.raw, enc.base = labels, fields
	}
	dims, err := textFields(dimensions, true)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(len(labels) + len(dimensions))
	b.WriteByte('{')
	base := enc.base
	for len(base) > 0 || len(dims) > 0 {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		if len(dims) == 0 || len(base) > 0 && base[0].name < dims[0].name {
			b.WriteString(base[0].pair)
			base = base[1:]
			continue
		}
		// Dimension labels take precedence on a collision, as in Remote Write.
		if len(base) > 0 && base[0].name == dims[0].name {
			base = base[1:]
		}
		b.WriteString(dims[0].pair)
		dims = dims[1:]
	}
	b.WriteByte('}')
	return b.String(), nil
}
