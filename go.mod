module github.com/universaltill/ut-plugin-page-appointments

go 1.27.1

require github.com/universaltill/universal-till/sdk/plugin v1.1.1-0.20261128073700-0e049b0868b0

// LOCAL DEBUG ONLY (owner 2026-12-16, booking customers): the customers_names
// host function is in the till branch feat/stripe-app-connect-till, not yet
// in a tagged SDK. Replace with the new pseudo-version once that till branch
// merges; never commit this line to main.
replace github.com/universaltill/universal-till/sdk/plugin => ../wt-till-stripeapp/sdk/plugin
