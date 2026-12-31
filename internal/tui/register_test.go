package tui

import (
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

// INVENTORY: register.host.1
func TestRegisterFormSingleHostHidesSelection(t *testing.T) {
	value := newForm("register")
	value.values[0] = "https://example.invalid/flake"
	value.values[1] = "main"
	value.values[2] = "old-name"
	applyRegisterHosts(value, []string{"only-host"})
	if value.values[2] != "only-host" || !value.hideHost || value.visible(2) {
		t.Fatalf("single host not applied: values=%v hide=%t visible=%t", value.values, value.hideHost, value.visible(2))
	}
	model := model{width: 100, height: 40, form: value}
	view := model.viewFormScreen()
	if strings.Contains(view, "only-host") && strings.Contains(view, "hostname") && strings.Contains(view, "▸ hostname") {
		t.Fatalf("hidden host field rendered:\n%s", view)
	}
}

// INVENTORY: register.host.2
func TestRegisterFormMultipleHostsUsesChoices(t *testing.T) {
	value := newForm("register")
	value.values[0] = "https://example.invalid/flake"
	value.values[2] = "beta"
	applyRegisterHosts(value, []string{"alpha", "beta", "gamma"})
	if value.hideHost || !value.visible(2) {
		t.Fatalf("host field hidden with multiple hosts")
	}
	if len(value.choices[2]) != 3 || value.values[2] != "beta" {
		t.Fatalf("unexpected choices %+v value %q", value.choices[2], value.values[2])
	}
	applyRegisterHosts(value, nil)
	if value.hideHost || value.choices[2] != nil {
		t.Fatal("zero host result did not restore manual field")
	}
}

// INVENTORY: register.host.3
func TestRegisterFormOpensWithDetectedHostField(t *testing.T) {
	device := httpapi.Device{ID: "dev", Hostname: "devbox"}
	form := newRegisterForm(device, httpapi.Status{Account: "den"})
	if form.kind != "register" || form.visible(2) != true {
		t.Fatal("register form should start with a host field before detection")
	}
}
