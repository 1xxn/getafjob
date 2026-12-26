package views

import (
	"context"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// SettingsConsoleData are the settings of the service with where each comes from.
type SettingsConsoleData struct {
	Name    string
	Current operator.Current
	Values  operator.Settings // what the forms show: the settings in force, or what was typed and not taken
	Errors  map[string]string
	Billing bool
}

func (d SettingsConsoleData) headline(ctx context.Context) string {
	return T(ctx, "admin.settings.is."+d.Current.SignUp)
}

// field is a control of a setting; without a hint of its own it says what the default is.
func (d SettingsConsoleData) field(ctx context.Context, key string) ui.FieldProps {
	p := ui.FieldProps{ID: "s-" + strings.ReplaceAll(key, ".", "-"), Name: key, Label: T(ctx, "admin.setting."+key), Error: d.Errors[key]}
	if h := T(ctx, "admin.setting."+key+"_hint"); h != "admin.setting."+key+"_hint" {
		p.Hint = h
	}
	return p
}

func (d SettingsConsoleData) number(ctx context.Context, key string, n int) ui.InputProps {
	p := ui.InputProps{FieldProps: d.field(ctx, key), Type: "number", Value: strconv.Itoa(n)}
	p.Attrs = map[string]any{"min": "0", "inputmode": "numeric"}
	return p
}

func (d SettingsConsoleData) signUps(ctx context.Context) ui.PicksProps {
	p := ui.PicksProps{ID: "s-sign_up", Name: "sign_up", Legend: T(ctx, "admin.setting.sign_up"), Stack: true, Error: d.Errors["sign_up"]}
	for _, v := range []string{operator.SignUpOpen, operator.SignUpWaitlist, operator.SignUpClosed} {
		p.Options = append(p.Options, ui.Option{Value: v, Label: T(ctx, "admin.sign_up."+v), Hint: T(ctx, "admin.sign_up."+v+"_hint"), Selected: d.Values.SignUp == v})
	}
	return p
}

func (d SettingsConsoleData) switches(ctx context.Context, prefix string, names []string, on map[string]bool) []ui.CheckProps {
	var out []ui.CheckProps
	for _, n := range names {
		f := d.field(ctx, prefix+n)
		out = append(out, ui.CheckProps{ID: f.ID, Name: f.Name, Label: f.Label, Hint: f.Hint, Error: f.Error, Checked: on[n], Switch: true})
	}
	return out
}

// changed are the settings of a part that differ from their default, with who changed them.
func (d SettingsConsoleData) changed(prefixes ...string) (out []operator.Setting) {
	for _, r := range d.Current.Rows {
		for _, p := range prefixes {
			if r.Changed != nil && (r.Key == p || strings.HasSuffix(p, ".") && strings.HasPrefix(r.Key, p)) {
				out = append(out, r)
			}
		}
	}
	return out
}

// settingName names a setting; the rule of an application system has the name of the system.
func settingName(ctx context.Context, key string) string {
	if system, ok := strings.CutPrefix(key, "device."); ok {
		return application.SystemName(system)
	}
	return T(ctx, "admin.setting."+key)
}

func (d SettingsConsoleData) deviceRule(ctx context.Context, system string) ui.SelectProps {
	key := "device." + system
	p := ui.SelectProps{FieldProps: ui.FieldProps{ID: "s-device-" + system, Name: key, Label: settingName(ctx, key), Error: d.Errors[key]}}
	for _, r := range operator.DeviceRules {
		p.Options = append(p.Options, ui.Option{Value: r, Label: T(ctx, "admin.device."+r), Selected: d.Values.Devices[system] == r})
	}
	return p
}

// settingValue is the value of a setting in words.
func settingValue(ctx context.Context, key string, v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return T(ctx, "admin.settings.on")
		}
		return T(ctx, "admin.settings.off")
	case int:
		return numberOr(ctx, x)
	case float64: // from the log
		return numberOr(ctx, int(x))
	case string:
		if key == "sign_up" {
			return T(ctx, "admin.sign_up."+x)
		}
		if strings.HasPrefix(key, "device.") {
			return T(ctx, "admin.device."+x)
		}
		return or(x, T(ctx, "admin.settings.empty"))
	}
	return T(ctx, "admin.settings.empty")
}

func numberOr(ctx context.Context, n int) string {
	if n == 0 {
		return T(ctx, "admin.settings.no_limit")
	}
	return Number(ctx, n)
}

// serverName is what a setting of the server is for.
func serverName(ctx context.Context, name string) string {
	key := "admin.on_server." + strings.ToLower(strings.TrimPrefix(name, "GETAFJOB_"))
	if t := T(ctx, key); t != key {
		return t
	}
	return name
}

// lines shows a text of several lines the way it is typed.
func lines(t string) string {
	parts := strings.Split(t, ";")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, "\n")
}
