package views

import "context"

// BillingOn reports whether the instance sells plans; pages then link to the plan and its invoices.
func BillingOn(ctx context.Context) bool { return Enabled(ctx).Billing }
