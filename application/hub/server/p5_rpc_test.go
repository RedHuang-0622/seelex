package server

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestAccountUpsertSettingsPatchNeverCarriesAPIKey(t *testing.T) {
	patch := accountUpsertPatch(contracthub.AccountUpsertParams{
		SessionID: "s-account",
		Draft: &dto.AccountDraft{
			Role: "main", Provider: "openai", Model: "gpt-test", APIKey: "secret-value",
		},
	})
	if patch["api_key_set"] != true {
		t.Fatalf("api_key_set = %+v", patch["api_key_set"])
	}
	for _, key := range []string{"api_key", "APIKey", "secret"} {
		if _, exists := patch[key]; exists {
			t.Fatalf("settings patch leaked credential field %q: %+v", key, patch)
		}
	}
}
