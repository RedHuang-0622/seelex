package policy

import (
	"reflect"
	"testing"

	"github.com/RedHuang-0622/seelex/kernel/limit/profile"
)

func TestProfileFacadeTypesAreBackendIdentity(t *testing.T) {
	if reflect.TypeOf(ProfileDeps{}) != reflect.TypeOf(profile.Deps{}) {
		t.Fatal("ProfileDeps is not the Backend identity")
	}
	if reflect.TypeOf(ProfileGate(nil)) != reflect.TypeOf(profile.Gate(nil)) {
		t.Fatal("ProfileGate is not the Backend identity")
	}
}
