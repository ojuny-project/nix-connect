package service

import (
	"strings"
	"testing"
)

func TestBuildRoutesEscalateOnlyOnSignal(t *testing.T) {
	routes := buildRoutes("/mnt", "/mnt/var/tmp/nix-connect-install/eval-store")
	if len(routes) != 3 {
		t.Fatalf("got %d routes, want 3", len(routes))
	}
	if got := strings.Join(routes[0], " "); got != "--eval-store /mnt" {
		t.Fatalf("first route is %q, want the shared eval store", got)
	}
	if got := strings.Join(routes[1], " "); got != "--eval-store /mnt/var/tmp/nix-connect-install/eval-store" {
		t.Fatalf("second route is %q, want the separate eval store", got)
	}
	if len(routes[2]) != 0 {
		t.Fatalf("third route is %q, want no eval store flag", strings.Join(routes[2], " "))
	}
}

func TestBuildArgumentsUseOutLinkNotPrintedPaths(t *testing.T) {
	arguments := strings.Join(buildArguments(
		"/mnt",
		"/mnt/var/tmp/nix-connect-install/flake",
		"nixosConfigurations.ojuny.config.system.build.toplevel",
		"/nix/var/nix/builds",
		"/mnt/var/tmp/nix-connect-install/toplevel",
		[]string{"--eval-store", "/mnt"},
	), " ")
	if strings.Contains(arguments, "--print-out-paths") {
		t.Fatalf("arguments still print store paths: %s", arguments)
	}
	for _, expected := range []string{
		"--store /mnt",
		"--eval-store /mnt",
		"--out-link /mnt/var/tmp/nix-connect-install/toplevel",
		"/mnt/var/tmp/nix-connect-install/flake#nixosConfigurations.ojuny.config.system.build.toplevel",
	} {
		if !strings.Contains(arguments, expected) {
			t.Fatalf("arguments are missing %q: %s", expected, arguments)
		}
	}
}
