package destinations

import (
	"github.com/kkjorsvik/launchpad/platform/domain"
	"testing"
)

func TestValidateDestination(t *testing.T) {
	valid := func() domain.DestinationBindingSettings {
		return domain.DestinationBindingSettings{DestinationType: domain.DestinationECS, Locator: map[string]string{"account_id": "123456789012", "region": "us-east-1", "cluster": "test-cluster", "service": "test-service"}}
	}
	if err := Validate(valid()); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*domain.DestinationBindingSettings){
		func(s *domain.DestinationBindingSettings) { s.DestinationType = "unknown" },
		func(s *domain.DestinationBindingSettings) { delete(s.Locator, "account_id") },
		func(s *domain.DestinationBindingSettings) { s.Locator["account_id"] = "123" },
		func(s *domain.DestinationBindingSettings) { s.Locator["region"] = "https://example.com" },
		func(s *domain.DestinationBindingSettings) { s.Locator["service"] = "../other" },
		func(s *domain.DestinationBindingSettings) { s.Locator["password"] = "canary" },
		func(s *domain.DestinationBindingSettings) {
			id := domain.ProviderConnectionID("")
			s.ExecutionConnectionID = &id
		},
	} {
		s := valid()
		change(&s)
		if err := Validate(s); err != domain.ErrInvalidDestinationBinding {
			t.Fatalf("invalid locator accepted: %v", err)
		}
	}
}
