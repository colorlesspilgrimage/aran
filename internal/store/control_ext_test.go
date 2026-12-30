package store

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func createConfigOrg(t *testing.T, c *Control) types.Org {
	t.Helper()
	ctx := testCtx(t)
	testOrgSeq++
	u, err := c.CreateUser(ctx, fmt.Sprintf("cfgowner%d@example.com", testOrgSeq), "Cfg Owner")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := c.CreateOrg(ctx, fmt.Sprintf("Cfg Org %d", testOrgSeq), u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	return org
}

func nonexistentOrgID() types.ID {
	return types.NewID("org")
}

func TestControlExtImplemented(t *testing.T) {
	c, _, _ := openTestControl(t)
	if _, ok := ControlExtOf(c); !ok {
		t.Fatal("ControlExtOf(control) = false, want true")
	}
}

func TestProviderConfigRoundTripAndUpsert(t *testing.T) {
	ctx := testCtx(t)
	c, _, clk := openTestControl(t)
	org := createConfigOrg(t, c)
	orgID := org.ID

	secret := []byte{0x00, 0x01, 0x7f, 0x80, 0xfe, 0xff, 's', 'e', 'c'}
	in := ProviderConfig{
		OrgID:     orgID,
		Provider:  "anthropic-main",
		Kind:      "anthropic",
		BaseURL:   "https://api.example.test/v1",
		Model:     "claude-test",
		Secret:    secret,
		OAuthMeta: `{"scope":"chat"}`,
		TosAckVer: 3,
		Enabled:   true,
	}
	if err := c.PutProviderConfig(ctx, in); err != nil {
		t.Fatalf("PutProviderConfig: %v", err)
	}

	got, err := c.GetProviderConfig(ctx, orgID, in.Provider)
	if err != nil {
		t.Fatalf("GetProviderConfig: %v", err)
	}
	if got.OrgID != orgID || got.Provider != in.Provider || got.Kind != in.Kind ||
		got.BaseURL != in.BaseURL || got.Model != in.Model || got.OAuthMeta != in.OAuthMeta ||
		got.TosAckVer != in.TosAckVer || got.Enabled != in.Enabled {
		t.Errorf("roundtrip mismatch:\n got %+v\nwant %+v", got, in)
	}
	if string(got.Secret) != string(secret) {
		t.Errorf("Secret = %v, want %v", got.Secret, secret)
	}
	if !got.CreatedAt.Equal(baseTime()) {
		t.Errorf("CreatedAt = %s, want %s", got.CreatedAt, baseTime())
	}
	if !got.UpdatedAt.Equal(baseTime()) {
		t.Errorf("UpdatedAt = %s, want %s", got.UpdatedAt, baseTime())
	}

	// Upsert: same natural key (org_id, provider), new values plus nil secret.
	clk.Advance(time.Minute)
	upd := ProviderConfig{
		OrgID:     orgID,
		Provider:  in.Provider,
		Kind:      "openai_compat",
		BaseURL:   "https://other.example.test",
		Model:     "model-2",
		Secret:    nil,
		OAuthMeta: `{}`,
		TosAckVer: 9,
		Enabled:   false,
	}
	if err := c.PutProviderConfig(ctx, upd); err != nil {
		t.Fatalf("PutProviderConfig upsert: %v", err)
	}
	got, err = c.GetProviderConfig(ctx, orgID, in.Provider)
	if err != nil {
		t.Fatalf("GetProviderConfig after upsert: %v", err)
	}
	if got.Kind != upd.Kind || got.BaseURL != upd.BaseURL || got.Model != upd.Model ||
		got.OAuthMeta != upd.OAuthMeta || got.TosAckVer != upd.TosAckVer || got.Enabled != upd.Enabled {
		t.Errorf("upsert values mismatch:\n got %+v\nwant %+v", got, upd)
	}
	if got.Secret != nil {
		t.Errorf("Secret = %v, want nil", got.Secret)
	}
	if !got.CreatedAt.Equal(baseTime()) {
		t.Errorf("CreatedAt after upsert = %s, want %s (preserved)", got.CreatedAt, baseTime())
	}
	wantUpdated := baseTime().Add(time.Minute)
	if !got.UpdatedAt.Equal(wantUpdated) {
		t.Errorf("UpdatedAt after upsert = %s, want %s", got.UpdatedAt, wantUpdated)
	}

	// A second provider under the same org is independent.
	other := ProviderConfig{OrgID: orgID, Provider: "second", Kind: "openai", Enabled: true, Secret: []byte{}}
	if err := c.PutProviderConfig(ctx, other); err != nil {
		t.Fatalf("PutProviderConfig second: %v", err)
	}
	gotOther, err := c.GetProviderConfig(ctx, orgID, "second")
	if err != nil {
		t.Fatalf("GetProviderConfig second: %v", err)
	}
	if !gotOther.Enabled || gotOther.Provider != "second" {
		t.Errorf("second provider = %+v", gotOther)
	}
	// Untouched provider retains its values.
	got, err = c.GetProviderConfig(ctx, orgID, in.Provider)
	if err != nil {
		t.Fatalf("GetProviderConfig after second: %v", err)
	}
	if got.Model != upd.Model {
		t.Errorf("Model = %q, want %q", got.Model, upd.Model)
	}
}

func TestProviderConfigListOrdering(t *testing.T) {
	ctx := testCtx(t)
	c, _, _ := openTestControl(t)
	org := createConfigOrg(t, c)
	otherOrg := createConfigOrg(t, c)

	// Empty org lists nothing (non-nil empty slice).
	empty, err := c.ListProviderConfigs(ctx, org.ID)
	if err != nil {
		t.Fatalf("ListProviderConfigs empty: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("ListProviderConfigs empty = %v, want none", empty)
	}

	for _, p := range []string{"zeta", "alpha", "mid", "beta"} {
		if err := c.PutProviderConfig(ctx, ProviderConfig{
			OrgID: org.ID, Provider: p, Kind: "openai", Model: "m-" + p,
		}); err != nil {
			t.Fatalf("PutProviderConfig %q: %v", p, err)
		}
	}
	if err := c.PutProviderConfig(ctx, ProviderConfig{
		OrgID: otherOrg.ID, Provider: "aaa-other-org", Kind: "openai",
	}); err != nil {
		t.Fatalf("PutProviderConfig other org: %v", err)
	}

	list, err := c.ListProviderConfigs(ctx, org.ID)
	if err != nil {
		t.Fatalf("ListProviderConfigs: %v", err)
	}
	want := []string{"alpha", "beta", "mid", "zeta"}
	if len(list) != len(want) {
		t.Fatalf("ListProviderConfigs len = %d, want %d", len(list), len(want))
	}
	for i, w := range want {
		if list[i].Provider != w {
			t.Errorf("list[%d].Provider = %q, want %q", i, list[i].Provider, w)
		}
		if list[i].Model != "m-"+w {
			t.Errorf("list[%d].Model = %q, want %q", i, list[i].Model, "m-"+w)
		}
		if list[i].OrgID != org.ID {
			t.Errorf("list[%d].OrgID = %q, want %q", i, list[i].OrgID, org.ID)
		}
	}

	// Deleting one provider leaves the rest in order.
	if err := c.DeleteProviderConfig(ctx, org.ID, "beta"); err != nil {
		t.Fatalf("DeleteProviderConfig: %v", err)
	}
	list, err = c.ListProviderConfigs(ctx, org.ID)
	if err != nil {
		t.Fatalf("ListProviderConfigs after delete: %v", err)
	}
	want = []string{"alpha", "mid", "zeta"}
	if len(list) != len(want) {
		t.Fatalf("ListProviderConfigs after delete len = %d, want %d", len(list), len(want))
	}
	for i, w := range want {
		if list[i].Provider != w {
			t.Errorf("list after delete[%d].Provider = %q, want %q", i, list[i].Provider, w)
		}
	}
}

func TestProviderConfigDeleteIdempotentAndNotFound(t *testing.T) {
	ctx := testCtx(t)
	c, _, _ := openTestControl(t)
	org := createConfigOrg(t, c)

	if _, err := c.GetProviderConfig(ctx, org.ID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetProviderConfig missing err = %v, want ErrNotFound", err)
	}
	// Deleting something that never existed is not an error.
	if err := c.DeleteProviderConfig(ctx, org.ID, "missing"); err != nil {
		t.Errorf("DeleteProviderConfig absent: %v", err)
	}

	if err := c.PutProviderConfig(ctx, ProviderConfig{OrgID: org.ID, Provider: "p", Kind: "openai"}); err != nil {
		t.Fatalf("PutProviderConfig: %v", err)
	}
	if err := c.DeleteProviderConfig(ctx, org.ID, "p"); err != nil {
		t.Fatalf("DeleteProviderConfig: %v", err)
	}
	if _, err := c.GetProviderConfig(ctx, org.ID, "p"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetProviderConfig after delete err = %v, want ErrNotFound", err)
	}
	if err := c.DeleteProviderConfig(ctx, org.ID, "p"); err != nil {
		t.Errorf("DeleteProviderConfig second: %v", err)
	}
}

func TestProviderConfigMissingOrg(t *testing.T) {
	ctx := testCtx(t)
	c, _, _ := openTestControl(t)
	err := c.PutProviderConfig(ctx, ProviderConfig{
		OrgID: nonexistentOrgID(), Provider: "p", Kind: "openai",
	})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("PutProviderConfig missing org err = %v, want ErrNotFound", err)
	}
	if err == nil {
		t.Error("PutProviderConfig missing org returned nil error")
	}
}

func TestMailConfigRoundTripAndUpsert(t *testing.T) {
	ctx := testCtx(t)
	c, _, clk := openTestControl(t)
	org := createConfigOrg(t, c)

	if _, err := c.GetMailConfig(ctx, org.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetMailConfig absent err = %v, want ErrNotFound", err)
	}

	secret := []byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0xff}
	in := MailConfig{
		OrgID:   org.ID,
		Kind:    "smtp",
		Address: "billing@example.test",
		Secret:  secret,
		Meta:    `{"host":"smtp.example.test","port":587}`,
	}
	if err := c.PutMailConfig(ctx, in); err != nil {
		t.Fatalf("PutMailConfig: %v", err)
	}
	got, err := c.GetMailConfig(ctx, org.ID)
	if err != nil {
		t.Fatalf("GetMailConfig: %v", err)
	}
	if got.OrgID != org.ID || got.Kind != in.Kind || got.Address != in.Address || got.Meta != in.Meta {
		t.Errorf("roundtrip mismatch:\n got %+v\nwant %+v", got, in)
	}
	if string(got.Secret) != string(secret) {
		t.Errorf("Secret = %v, want %v", got.Secret, secret)
	}
	if !got.CreatedAt.Equal(baseTime()) {
		t.Errorf("CreatedAt = %s, want %s", got.CreatedAt, baseTime())
	}
	if !got.UpdatedAt.Equal(baseTime()) {
		t.Errorf("UpdatedAt = %s, want %s", got.UpdatedAt, baseTime())
	}

	clk.Advance(2 * time.Minute)
	upd := MailConfig{
		OrgID:   org.ID,
		Kind:    "gmail",
		Address: "new@example.test",
		Secret:  nil,
		Meta:    `{}`,
	}
	if err := c.PutMailConfig(ctx, upd); err != nil {
		t.Fatalf("PutMailConfig upsert: %v", err)
	}
	got, err = c.GetMailConfig(ctx, org.ID)
	if err != nil {
		t.Fatalf("GetMailConfig after upsert: %v", err)
	}
	if got.Kind != upd.Kind || got.Address != upd.Address || got.Meta != upd.Meta {
		t.Errorf("upsert mismatch:\n got %+v\nwant %+v", got, upd)
	}
	if got.Secret != nil {
		t.Errorf("Secret = %v, want nil", got.Secret)
	}
	if !got.CreatedAt.Equal(baseTime()) {
		t.Errorf("CreatedAt after upsert = %s, want %s (preserved)", got.CreatedAt, baseTime())
	}
	if want := baseTime().Add(2 * time.Minute); !got.UpdatedAt.Equal(want) {
		t.Errorf("UpdatedAt after upsert = %s, want %s", got.UpdatedAt, want)
	}
}

func TestMailConfigDeleteIdempotentAndMissingOrg(t *testing.T) {
	ctx := testCtx(t)
	c, _, _ := openTestControl(t)
	org := createConfigOrg(t, c)

	if err := c.DeleteMailConfig(ctx, org.ID); err != nil {
		t.Errorf("DeleteMailConfig absent: %v", err)
	}
	if err := c.PutMailConfig(ctx, MailConfig{OrgID: org.ID, Kind: "smtp", Address: "a@example.test"}); err != nil {
		t.Fatalf("PutMailConfig: %v", err)
	}
	if err := c.DeleteMailConfig(ctx, org.ID); err != nil {
		t.Fatalf("DeleteMailConfig: %v", err)
	}
	if _, err := c.GetMailConfig(ctx, org.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetMailConfig after delete err = %v, want ErrNotFound", err)
	}
	if err := c.DeleteMailConfig(ctx, org.ID); err != nil {
		t.Errorf("DeleteMailConfig second: %v", err)
	}
	if err := c.PutMailConfig(ctx, MailConfig{OrgID: nonexistentOrgID(), Kind: "smtp", Address: "x@example.test"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("PutMailConfig missing org err = %v, want ErrNotFound", err)
	}
}

func TestTregConfigRoundTripAndUpsert(t *testing.T) {
	ctx := testCtx(t)
	c, _, clk := openTestControl(t)
	org := createConfigOrg(t, c)

	if _, err := c.GetTregConfig(ctx, org.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetTregConfig absent err = %v, want ErrNotFound", err)
	}

	secret := []byte("treg-token-\x00\x01\xff")
	if err := c.PutTregConfig(ctx, TregConfig{OrgID: org.ID, Mode: "own_token", Secret: secret}); err != nil {
		t.Fatalf("PutTregConfig: %v", err)
	}
	got, err := c.GetTregConfig(ctx, org.ID)
	if err != nil {
		t.Fatalf("GetTregConfig: %v", err)
	}
	if got.OrgID != org.ID || got.Mode != "own_token" {
		t.Errorf("roundtrip mismatch: %+v", got)
	}
	if string(got.Secret) != string(secret) {
		t.Errorf("Secret = %v, want %v", got.Secret, secret)
	}
	if !got.CreatedAt.Equal(baseTime()) {
		t.Errorf("CreatedAt = %s, want %s", got.CreatedAt, baseTime())
	}
	if !got.UpdatedAt.Equal(baseTime()) {
		t.Errorf("UpdatedAt = %s, want %s", got.UpdatedAt, baseTime())
	}

	clk.Advance(3 * time.Hour)
	if err := c.PutTregConfig(ctx, TregConfig{OrgID: org.ID, Mode: "platform", Secret: nil}); err != nil {
		t.Fatalf("PutTregConfig upsert: %v", err)
	}
	got, err = c.GetTregConfig(ctx, org.ID)
	if err != nil {
		t.Fatalf("GetTregConfig after upsert: %v", err)
	}
	if got.Mode != "platform" {
		t.Errorf("Mode after upsert = %q, want platform", got.Mode)
	}
	if got.Secret != nil {
		t.Errorf("Secret after upsert = %v, want nil", got.Secret)
	}
	if !got.CreatedAt.Equal(baseTime()) {
		t.Errorf("CreatedAt after upsert = %s, want %s (preserved)", got.CreatedAt, baseTime())
	}
	if want := baseTime().Add(3 * time.Hour); !got.UpdatedAt.Equal(want) {
		t.Errorf("UpdatedAt after upsert = %s, want %s", got.UpdatedAt, want)
	}
}

func TestTregConfigDeleteIdempotentAndMissingOrg(t *testing.T) {
	ctx := testCtx(t)
	c, _, _ := openTestControl(t)
	org := createConfigOrg(t, c)

	if err := c.DeleteTregConfig(ctx, org.ID); err != nil {
		t.Errorf("DeleteTregConfig absent: %v", err)
	}
	if err := c.PutTregConfig(ctx, TregConfig{OrgID: org.ID, Mode: "end_user"}); err != nil {
		t.Fatalf("PutTregConfig: %v", err)
	}
	if err := c.DeleteTregConfig(ctx, org.ID); err != nil {
		t.Fatalf("DeleteTregConfig: %v", err)
	}
	if _, err := c.GetTregConfig(ctx, org.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetTregConfig after delete err = %v, want ErrNotFound", err)
	}
	if err := c.DeleteTregConfig(ctx, org.ID); err != nil {
		t.Errorf("DeleteTregConfig second: %v", err)
	}
	if err := c.PutTregConfig(ctx, TregConfig{OrgID: nonexistentOrgID(), Mode: "platform"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("PutTregConfig missing org err = %v, want ErrNotFound", err)
	}
}

func TestControlExtNilHandle(t *testing.T) {
	ctx := testCtx(t)
	var c *Control
	if err := c.PutProviderConfig(ctx, ProviderConfig{OrgID: "org_x", Provider: "p"}); err == nil {
		t.Error("nil control PutProviderConfig returned nil error")
	}
	if _, err := c.GetProviderConfig(ctx, "org_x", "p"); err == nil {
		t.Error("nil control GetProviderConfig returned nil error")
	}
	if _, err := c.ListProviderConfigs(ctx, "org_x"); err == nil {
		t.Error("nil control ListProviderConfigs returned nil error")
	}
	if err := c.DeleteProviderConfig(ctx, "org_x", "p"); err == nil {
		t.Error("nil control DeleteProviderConfig returned nil error")
	}
	if err := c.PutMailConfig(ctx, MailConfig{OrgID: "org_x"}); err == nil {
		t.Error("nil control PutMailConfig returned nil error")
	}
	if _, err := c.GetMailConfig(ctx, "org_x"); err == nil {
		t.Error("nil control GetMailConfig returned nil error")
	}
	if err := c.DeleteMailConfig(ctx, "org_x"); err == nil {
		t.Error("nil control DeleteMailConfig returned nil error")
	}
	if err := c.PutTregConfig(ctx, TregConfig{OrgID: "org_x"}); err == nil {
		t.Error("nil control PutTregConfig returned nil error")
	}
	if _, err := c.GetTregConfig(ctx, "org_x"); err == nil {
		t.Error("nil control GetTregConfig returned nil error")
	}
	if err := c.DeleteTregConfig(ctx, "org_x"); err == nil {
		t.Error("nil control DeleteTregConfig returned nil error")
	}
}
