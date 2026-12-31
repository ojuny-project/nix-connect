package cli

import (
	"strings"
	"testing"
)

func TestRegisterAutoDetectsSingleHost(t *testing.T) {
	service := &scriptedService{fakeService: &fakeService{hosts: []string{"alpha"}}}
	if _, err := runScripted(t, service, "register", "--flake", "repo", "peer"); err != nil {
		t.Fatal(err)
	}
	if service.registerReq.Host != "alpha" {
		t.Fatalf("host = %q", service.registerReq.Host)
	}
	if service.inspect.Repository != "repo" || service.inspect.Branch != "main" {
		t.Fatalf("inspect request %+v", service.inspect)
	}
}

func TestRegisterWithMultipleHostsRequiresSelection(t *testing.T) {
	service := &scriptedService{fakeService: &fakeService{hosts: []string{"alpha", "beta"}}}
	_, err := runScripted(t, service, "register", "--flake", "repo", "peer")
	if err == nil || !strings.Contains(err.Error(), "multiple hosts (alpha, beta)") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRegisterExplicitHostSkipsInspect(t *testing.T) {
	service := &scriptedService{fakeService: &fakeService{hosts: []string{"alpha", "beta"}}}
	if _, err := runScripted(t, service, "register", "--flake", "repo", "--host", "beta", "peer"); err != nil {
		t.Fatal(err)
	}
	if service.registerReq.Host != "beta" || service.inspect.Repository != "" {
		t.Fatalf("unexpected register=%+v inspect=%+v", service.registerReq, service.inspect)
	}
}
