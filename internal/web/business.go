package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// BusinessStat is how the instance does. Weeks are the last seven days, everything else the last 30.
type BusinessStat struct {
	Accounts, New, Seen, Agents  int // accounts; made and used in the last week; agents that are on
	SentWeek, SentMonth, Senders int
	SentLately                   int // in the last three hours
	Alone                        int // of SentMonth: sent without asking anybody
	Confirmed, Invited, Declined int
	Overdue                      int // planned applications that wait far beyond their time
	Forms                        []FormStat
}

// FormStat is what became of the last day's applications on one job system.
type FormStat struct {
	System       string
	Sent, Failed int
}

func percent(n, of int) string {
	if of == 0 {
		return "-"
	}
	return strconv.Itoa((100*n+of/2)/of) + " %"
}

// adminBusiness shows the numbers of the business and the declarations a person has to look at.
func (s *Server) adminBusiness(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	b, err := s.Ops.Business(ctx, time.Now())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.AdminBusinessData{Name: u.DisplayName, Notice: adminNotice(r)}
	row := func(key, value string, tone ui.Tone) {
		d.Rows = append(d.Rows, views.AdminSystemRow{Key: "admin.business." + key, Value: value, Tone: tone})
	}
	num := func(key string, n int) { row(key, views.Number(ctx, n), "") }
	num("accounts", b.Accounts)
	num("new", b.New)
	num("seen", b.Seen)
	num("agents", b.Agents)
	num("sent_week", b.SentWeek)
	num("sent_month", b.SentMonth)
	num("senders", b.Senders)
	row("alone", percent(b.Alone, b.SentMonth), "")
	row("confirmed", percent(b.Confirmed, b.SentMonth), "")
	num("invited", b.Invited)
	num("declined", b.Declined)
	if b.Overdue > 0 {
		row("overdue", views.Number(ctx, b.Overdue), ui.Warning)
	}
	for _, f := range b.Forms {
		tone := ui.Tone("")
		if f.Failed > f.Sent {
			tone = ui.Danger
		}
		d.Forms = append(d.Forms, views.AdminFormRow{System: f.System, Sent: f.Sent, Failed: f.Failed, Tone: tone})
	}
	if s.Billing.Enabled() {
		n, err := s.Billing.Numbers(ctx)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		offers, err := s.Billing.Offers(ctx)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		for _, o := range offers {
			if o.PriceCents > 0 {
				d.Plans = append(d.Plans, views.AdminPlanRow{Name: o.Name, Count: n.Paying[o.Key]})
			}
		}
		row("income", i18n.Euro(views.Locale(ctx), n.Cents), "")
		num("ending", n.Ending)
		tone := ui.Tone("")
		if n.PastDue > 0 {
			tone = ui.Warning
		}
		row("past_due", views.Number(ctx, n.PastDue), tone)
		if n.Stuck > 0 {
			row("stuck", views.Number(ctx, n.Stuck), ui.Danger)
		}
		for _, x := range n.Declared {
			d.Declared = append(d.Declared, views.AdminDeclarationRow{ID: x.ID.String(), Kind: x.Kind, Received: views.When(ctx, x.ReceivedAt), Name: x.Statement.Name,
				Email: x.Statement.Email, Contract: x.Statement.Contract, Reason: x.Statement.Reason, Known: x.UserID != nil})
		}
	}
	s.render(w, r, http.StatusOK, views.AdminBusinessPage(d))
}

// adminDeclaration carries out a declaration of a known contract, or closes one that was dealt with by hand.
func (s *Server) adminDeclaration(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.Billing.Finish(r.Context(), id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "declaration", id)
	http.Redirect(w, r, "/admin/business?done=declaration", http.StatusSeeOther)
}
