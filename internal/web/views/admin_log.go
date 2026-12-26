package views

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// startHref are the first steps of a new instance.
var startHref = map[string]string{"settings": "/admin/settings", "sources": "/admin/jobs/sources", "invite": "/admin/customers/invite"}

// logText puts an entry of the log in words. The person it is about is linked beside it, not named in it.
func logText(ctx context.Context, e operator.Entry) string {
	key := "admin.log." + strings.TrimPrefix(e.Code, "admin.")
	args := make([]any, 0, 2*len(e.Details)+2)
	for k, v := range e.Details {
		args = append(args, k, fmt.Sprint(v))
	}
	switch e.Code {
	case "admin.role_changed", "admin.invitation_created":
		args = append(args, "role", T(ctx, "admin.role."+or(fmt.Sprint(e.Details["role"]), "user")))
	case "admin.refunded":
		n, _ := e.Details["cents"].(float64) // numbers come back from the database like this
		args = append(args, "money", price(ctx, int(n)))
	case "admin.maintenance_changed":
		on, _ := e.Details["on"].(bool)
		if key += "_off"; on || e.Details["do"] == "on" {
			key = strings.TrimSuffix(key, "_off") + "_on"
		}
	case "admin.sending_changed":
		on, _ := e.Details["hold"].(bool)
		if key += "_off"; on || e.Details["do"] == "hold" {
			key = strings.TrimSuffix(key, "_off") + "_on"
		}
	}
	if t := T(ctx, key, args...); t != key {
		return t
	}
	return e.Code
}

// logWho is who acted: a name, the command line or the service itself.
func logWho(ctx context.Context, e operator.Entry) string {
	switch e.Source {
	case operator.FromCommand:
		return T(ctx, "admin.log.command")
	case operator.FromSystem:
		return T(ctx, "admin.log.system")
	}
	return or(e.ActorName, or(e.ActorEmail, T(ctx, "admin.log.nobody")))
}

func logSubject(ctx context.Context, e operator.Entry) string {
	return or(e.SubjectName, T(ctx, "admin.log.gone"))
}

// LogData is the log.
type LogData struct {
	Name    string
	List    List
	Entries []operator.Entry
	Codes   []ui.Option
}

func (d LogData) headline(ctx context.Context) string {
	if len(d.Entries) == 0 || d.List.Paged || d.List.Narrowed() {
		return T(ctx, "admin.log.title")
	}
	return T(ctx, "admin.log.last", "when", Since(ctx, d.Entries[0].At), "name", logWho(ctx, d.Entries[0]))
}

func (d LogData) export() string {
	l := d.List
	l.Path = "/admin/log/export"
	return l.With("", "")
}

// LogCodes are the kinds of actions to choose from, by their names. What has no name is never written.
func LogCodes(ctx context.Context, codes []string, now string) []ui.Option {
	var out []ui.Option
	for _, c := range codes {
		key := "admin.log." + strings.TrimPrefix(c, "admin.")
		t := T(ctx, key+"_name")
		if t == key+"_name" {
			t = T(ctx, key)
		}
		if t == key {
			continue
		}
		t, _, _ = strings.Cut(t, ":") // what follows is of one entry
		t = strings.TrimSpace(strings.ReplaceAll(t, " {conversation}", ""))
		out = append(out, ui.Option{Value: c, Label: t, Selected: c == now})
	}
	slices.SortFunc(out, func(a, b ui.Option) int { return strings.Compare(a.Label, b.Label) })
	return append([]ui.Option{{Label: T(ctx, "admin.log.any")}}, out...)
}

// logDetails are what an entry says besides its sentence: the settings that changed, and why an allowance was given.
func logDetails(ctx context.Context, e operator.Entry) (out []string) {
	switch e.Code {
	case operator.CodeSettings:
		for k, v := range e.Details {
			name := T(ctx, "admin.setting."+k)
			if name == "admin.setting."+k {
				continue
			}
			if c, ok := v.(map[string]any); ok {
				name = T(ctx, "admin.log.from_to", "name", name, "from", settingValue(ctx, k, c["from"]), "to", settingValue(ctx, k, c["to"]))
			}
			out = append(out, name)
		}
		slices.Sort(out)
	case operator.CodeGift, "admin.refunded":
		if r, _ := e.Details["reason"].(string); r != "" {
			out = append(out, r)
		}
	}
	return out
}

// logDay are the entries of one day.
type logDay struct {
	Name    string
	Entries []operator.Entry
}

func logDays(ctx context.Context, list []operator.Entry) (out []logDay) {
	for _, e := range list {
		name := Weekday(ctx, e.At) + ", " + Date(ctx, e.At)
		if len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, logDay{Name: name})
		}
		out[len(out)-1].Entries = append(out[len(out)-1].Entries, e)
	}
	return out
}

func logTime(ctx context.Context, e operator.Entry, days bool) string {
	if days {
		return Short(ctx, e.At)
	}
	return e.At.In(Zone(ctx)).Format("15:04")
}
