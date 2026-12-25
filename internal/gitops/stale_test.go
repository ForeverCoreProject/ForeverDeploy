// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: GPL-2.0-or-later

package gitops

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestStaleVersions: a realm whose versions.env is behind the world server version Kargo put in its overlay is named;
// one in step, and an image Kargo does not move (the bot bridge's, mysql), are not.
func TestStaleVersions(t *testing.T) {
	site := t.TempDir()
	realmsDir := filepath.Join(site, "realms")
	for _, r := range []string{"g-ptr/normal", "g-live/normal"} {
		write(t, filepath.Join(realmsDir, r, "realm.env"), "FLAVOR=forever\n")
	}
	write(t, filepath.Join(realmsDir, "g-ptr/normal/versions.env"),
		"WORLDSERVER_TAG=v0.1.44-rc.7\nWORLDSERVER_INIT_TAG=v0.1.44-rc.7\nBOT_BRIDGE_TAG=v0.1.44-rc.7\n")
	write(t, filepath.Join(realmsDir, "g-live/normal/versions.env"),
		"WORLDSERVER_TAG=v0.1.45\nWORLDSERVER_INIT_TAG=v0.1.45\nBOT_BRIDGE_TAG=v0.1.45\n")
	overlay := func(tag string) string {
		return "images:\n" +
			"  - { name: SITE_REGISTRY/forever-bot-bridge, newName: r/forever-bot-bridge, newTag: " + tag + " }\n" +
			"  - { name: SITE_REGISTRY/forever-worldserver, newName: r/forever-worldserver, newTag: " + tag + " }\n" +
			"  - { name: mysql, newName: mysql, newTag: \"8.4\" }\n"
	}
	write(t, filepath.Join(site, "gitops/apps/g-ptr-normal/kustomization.yaml"), overlay("v0.1.46"))
	write(t, filepath.Join(site, "gitops/apps/g-live-normal/kustomization.yaml"), overlay("v0.1.45"))

	lines, err := StaleVersions(site, realmsDir, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 {
		t.Fatalf("want 1 line (g-ptr's world server), got %d: %q", len(lines), lines)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "realms/g-ptr/normal/versions.env: WORLDSERVER_TAG=") ||
			!strings.Contains(l, "v0.1.44-rc.7") ||
			!strings.Contains(l, "Kargo deployed v0.1.46") {
			t.Errorf("unexpected line: %s", l)
		}
	}
}
