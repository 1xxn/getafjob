package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/go-rod/rod"

	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

// stepKept is the step that keeps what the user typed (application.StepKept).
const stepKept = "kept"

// kept is a value the user typed into a form.
type kept struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// typed reads the values of the page that somebody can type or choose, by label. Files, passwords, codes and boxes are left
// out: a box may be a consent, which holds only for the moment it is given.
func typed(p *rod.Page) map[string]string {
	p = p.Timeout(5 * time.Second)
	defer p.CancelTimeout()
	st, err := browser.Extract(p)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, f := range st.Fields() {
		label := strings.TrimSpace(cmp.Or(f.Label, f.Name))
		if label == "" || f.InputType == "password" || f.InputType == "hidden" || f.Autocomplete == "one-time-code" {
			continue
		}
		switch f.Kind {
		case "text", "textarea", "richtext", "date", "combobox":
			out[label] = strings.TrimSpace(f.Value)
		case "select", "radio":
			for _, o := range f.Options {
				if o.Checked || f.Value != "" && (o.Value == f.Value || o.Label == f.Value) {
					out[label] = o.Label
				}
			}
		}
	}
	return out
}

// keep stores what the user typed since before, so that the next run of the application fills it in again. The rest comes
// from the same sources as the first time.
func (w *worker) keep(ctx context.Context, before map[string]string) {
	if before == nil {
		return
	}
	var list []kept
	for q, a := range typed(w.page) {
		if a != "" && a != before[q] && len(q) <= 2000 {
			list = append(list, kept{q, a})
		}
	}
	if len(list) == 0 {
		return
	}
	data, err := json.Marshal(map[string][]kept{stepKept: list})
	if err == nil {
		_, err = w.agent.Client.Checkpoint(auth(ctx, w.run.GetToken()), &runnerv1.CheckpointRequest{Step: stepKept, DataJson: data})
	}
	if err != nil {
		w.agent.log().WarnContext(ctx, "what the user typed was not kept", "run_id", w.run.GetRunId(), "err", err)
	}
}
