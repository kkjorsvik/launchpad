package domain

import (
	"errors"
	"testing"
)

func TestServiceLifecycleValidation(t *testing.T) {
	for _, u := range []ServiceMetadataUpdate{{0, "Name"}, {-1, "Name"}, {1, ""}, {1, " \t "}} {
		if !errors.Is(u.Validate(), ErrInvalidServiceLifecycle) {
			t.Errorf("accepted invalid update %+v", u)
		}
	}
	if err := (ServiceMetadataUpdate{1, "Valid"}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, a := range []ServiceEnvironmentAddition{{0, "env_a"}, {-1, "env_a"}, {1, ""}} {
		if !errors.Is(a.Validate(), ErrInvalidServiceLifecycle) {
			t.Errorf("accepted invalid addition %+v", a)
		}
	}
	if err := (ServiceEnvironmentAddition{1, "env_a"}).Validate(); err != nil {
		t.Fatal(err)
	}
}
