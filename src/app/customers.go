package app

import (
	"context"
	"fmt"

	"github.com/universaltill/universal-till/sdk/plugin"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// onCustomerErased handles core's customer.erased (owner 2026-12-16): every
// booking linked to that customer loses the link and stays, anonymous. The
// payload is the id only. A malformed id is ignored (nothing of ours can
// match it).
func onCustomerErased(ctx context.Context, repo *store.Repository, ev plugin.Event) error {
	var p struct {
		CustomerID string `json:"customer_id"`
	}
	if err := ev.Decode(&p); err != nil {
		return fmt.Errorf("appointments: bad customer.erased: %w", err)
	}
	if !store.ValidCustomerRef(p.CustomerID) {
		return nil
	}
	_, err := repo.ForgetCustomer(ctx, p.CustomerID)
	return err
}
