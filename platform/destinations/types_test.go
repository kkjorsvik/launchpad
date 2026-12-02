package destinations

import (
	"strings"
	"testing"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

func kubernetesSettings() domain.DestinationBindingSettings {
	return domain.DestinationBindingSettings{DestinationType: domain.DestinationKubernetes, Enabled: true, Locator: map[string]string{"cluster_id": "homelab.k3s", "namespace": "sites", "workload_kind": "deployment", "workload_name": "website"}}
}
func s3Settings() domain.DestinationBindingSettings {
	return domain.DestinationBindingSettings{DestinationType: domain.DestinationS3, Enabled: true, Locator: map[string]string{"account_id": "123456789012", "region": "us-east-1", "bucket": "example-site", "prefix": "sites/production"}}
}

func TestKubernetesLocator(t *testing.T) {
	for _, kind := range []string{"deployment", "statefulset", "daemonset", "cronjob"} {
		s := kubernetesSettings()
		s.Locator["workload_kind"] = kind
		if err := Validate(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, cluster := range []string{"home-k3s", "eks-prod", "gke.team", "aks-west", "self-hosted"} {
		s := kubernetesSettings()
		s.Locator["cluster_id"] = cluster
		s.Enabled = false
		if err := Validate(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ field, value string }{
		{"cluster_id", ""}, {"cluster_id", "https://cluster.example"}, {"cluster_id", "cluster:6443"}, {"cluster_id", "192.168.0.1"}, {"cluster_id", "../cluster"}, {"cluster_id", "UPPER"}, {"cluster_id", strings.Repeat("a", 64)},
		{"namespace", "a.b"}, {"namespace", "-team"}, {"namespace", strings.Repeat("a", 64)}, {"workload_kind", "pod"}, {"workload_kind", "Deployment"}, {"workload_name", "../site"}, {"workload_name", "site..name"}, {"workload_name", strings.Repeat("a.", 127) + "a"},
		{"kubeconfig", "canary"}, {"api_endpoint", "https://cluster.example"}, {"token", "canary"}, {"provider_type", "eks"},
	} {
		t.Run(tc.field+"/"+tc.value, func(t *testing.T) {
			s := kubernetesSettings()
			s.Locator[tc.field] = tc.value
			if err := Validate(s); err != domain.ErrInvalidDestinationBinding {
				t.Fatalf("invalid Kubernetes locator: %v", err)
			}
		})
	}
	s := kubernetesSettings()
	delete(s.Locator, "namespace")
	s.Locator["endpoint"] = "canary"
	if Validate(s) == nil {
		t.Fatal("unknown replacement field accepted")
	}
}

func TestS3Locator(t *testing.T) {
	for _, prefix := range []string{"", "site", "sites/production", "sites/v1.2_3", strings.Repeat("a", 1022)} {
		s := s3Settings()
		s.Locator["prefix"] = prefix
		if err := Validate(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, bucket := range []string{"example-site", "example.site", "abc", strings.Repeat("a", 63)} {
		s := s3Settings()
		s.Locator["bucket"] = bucket
		if err := Validate(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ field, value string }{
		{"account_id", "123"}, {"region", "https://example.com"}, {"bucket", "ab"}, {"bucket", "UPPER"}, {"bucket", "a..b"}, {"bucket", "a.-b"}, {"bucket", "192.168.0.1"}, {"bucket", "xn--test"}, {"bucket", "site--x-s3"}, {"bucket", "site-s3alias"}, {"bucket", "site.mrap"}, {"bucket", "site--table-s3"}, {"bucket", "site--ol-s3"}, {"bucket", "sthree-site"}, {"bucket", "amzn-s3-demo-site"}, {"bucket", strings.Repeat("a", 64)}, {"bucket", "https://site.example"},
		{"prefix", "/site"}, {"prefix", "site/"}, {"prefix", "site//prod"}, {"prefix", "site/../prod"}, {"prefix", "."}, {"prefix", "site/./prod"}, {"prefix", "site%2fprod"}, {"prefix", "site?token=canary"}, {"prefix", "site\\prod"}, {"prefix", "site prod"}, {"prefix", strings.Repeat("a", 1023)}, {"access_key", "canary"}, {"website_url", "https://example.com"}, {"execution_provider", "github"},
	} {
		t.Run(tc.field+"/"+tc.value, func(t *testing.T) {
			s := s3Settings()
			s.Locator[tc.field] = tc.value
			if err := Validate(s); err != domain.ErrInvalidDestinationBinding {
				t.Fatalf("invalid S3 locator: %v", err)
			}
		})
	}
	s := s3Settings()
	delete(s.Locator, "prefix")
	if Validate(s) == nil {
		t.Fatal("omitted prefix accepted")
	}
}
