package views

import (
	"context"
	"strconv"

	"github.com/a-h/templ"

	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// Form carries the values and errors of a form; Errors hold translated texts by field name.
type Form struct {
	Values map[string]string
	Checks map[string]bool
	Errors map[string]string
}

// field are the shared props of a control; key is the catalog key of its label.
func (f Form) field(ctx context.Context, name, key string) ui.FieldProps {
	return ui.FieldProps{Name: name, Label: T(ctx, key), Error: f.Errors[name]}
}

// input is a one-line field labelled with field.<name>.
func (f Form) input(ctx context.Context, name, typ, autocomplete string, maxLen int) ui.InputProps {
	return ui.InputProps{FieldProps: f.field(ctx, name, "field."+name), Type: typ, Value: f.Values[name], Autocomplete: autocomplete, MaxLength: maxLen}
}

// chips is a list field: a textarea with one entry per line that the tags script turns into a one-line input with
// removable chips. Without JavaScript the textarea stays as it is; the submitted value is the same.
func (f Form) chips(ctx context.Context, name string) ui.TextareaProps {
	p := ui.TextareaProps{FieldProps: f.field(ctx, name, "field."+name), Value: f.Values[name], MaxLength: 5000, Rows: 2}
	p.Hint = T(ctx, "field.chips_hint")
	p.Attrs = templ.Attributes{"data-tags": "", "data-tags-remove": T(ctx, "chips.remove"),
		"data-tags-added": T(ctx, "chips.added"), "data-tags-removed": T(ctx, "chips.removed")}
	if name == "locations" {
		p.Attrs["data-tags-suggest"] = "/places" // place names from the place index (#598)
	}
	return p
}

// check is a checkbox labelled with field.<name>.
func (f Form) check(ctx context.Context, name string) ui.CheckProps {
	return ui.CheckProps{Name: name, Label: T(ctx, "field."+name), Checked: f.Checks[name], Error: f.Errors[name]}
}

// picks are the values of a field as choices to tap, labelled with <prefix><value>.
func (f Form) picks(ctx context.Context, name, prefix string, values ...string) ui.PicksProps {
	p := ui.PicksProps{Name: name, Legend: T(ctx, "field."+name), Error: f.Errors[name]}
	for _, v := range values {
		p.Options = append(p.Options, ui.Option{Value: v, Label: T(ctx, prefix+v), Selected: f.Values[name] == v})
	}
	return p
}

// Travel words the most travel somebody accepts, in percent of their time.
func Travel(ctx context.Context, percent string) string {
	switch percent {
	case "0":
		return T(ctx, "travel.none")
	case "100":
		return T(ctx, "travel.any")
	}
	return T(ctx, "travel.upto", "n", percent)
}

// travel offers the usual limits and the one the user named in their own words.
func (f Form) travel(ctx context.Context) ui.PicksProps {
	p := ui.PicksProps{Name: "travel", Legend: T(ctx, "field.travel"), Error: f.Errors["travel"]}
	have := f.Values["travel"]
	n, err := strconv.Atoi(have)
	own := err == nil && n > 0 && n < 100
	for _, v := range []int{0, 25, 50, 75, 100} {
		if own && n < v {
			p.Options = append(p.Options, ui.Option{Value: have, Label: Travel(ctx, have), Selected: true})
		}
		own = own && n > v
		p.Options = append(p.Options, ui.Option{Value: strconv.Itoa(v), Label: Travel(ctx, strconv.Itoa(v)), Selected: have == strconv.Itoa(v)})
	}
	return p
}

// month formats a station date (YYYY-MM, YYYY or free text) for people: 03/2021.
func month(s string) string {
	if len(s) == 7 && s[4] == '-' {
		return s[5:] + "/" + s[:4]
	}
	return s
}
