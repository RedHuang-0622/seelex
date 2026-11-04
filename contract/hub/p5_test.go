package hub_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestP5ReadShapesCannotCarryCredentials(t *testing.T) {
	for _, value := range []any{dto.AccountDetails{}, dto.AccountBalance{}, protocol.SessionSSHInfo{}} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ToLower(string(encoded))
		for _, forbidden := range []string{`"api_key":`, `"password":`, `"private_key":`} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("%T wire contains credential field %s: %s", value, forbidden, text)
			}
		}
	}
	detail := reflect.TypeOf(dto.AccountDetails{})
	if _, exists := detail.FieldByName("APIKey"); exists {
		t.Fatal("AccountDetails.APIKey must not cross the host boundary")
	}
}
