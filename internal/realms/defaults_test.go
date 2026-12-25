// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: GPL-2.0-or-later

package realms

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ForeverCoreProject/ForeverDeploy/internal/repo"
)

var (
	finalTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	anyTag   = regexp.MustCompile(`^v\d+\.\d+\.\d+(-rc\.\d+)?$`)
)

// TestServerDefaultsInStep: the example realms' world servers start where versions.env says a site starts, live at
// LIVE_SERVER_TAG (a final release) and a test group (-ptr) at PTR_SERVER_TAG. The forever flavor's login server
// (BNETSERVER_TAG, ForeverBnetServer's) and a realm's bot bridge (BOT_BRIDGE_TAG, BotBridge's) have versions of their
// own: a final release for the login, a release for the bridge, neither tied to the world server's.
func TestServerDefaultsInStep(t *testing.T) {
	r := root(t)
	shared, err := repo.ReadEnv(filepath.Join(r, "versions.env"))
	if err != nil {
		t.Fatal(err)
	}
	live, ptr := shared["LIVE_SERVER_TAG"], shared["PTR_SERVER_TAG"]
	if !finalTag.MatchString(live) {
		t.Fatalf("LIVE_SERVER_TAG=%q: want a final release, vX.Y.Z", live)
	}
	if !anyTag.MatchString(ptr) {
		t.Fatalf("PTR_SERVER_TAG=%q: want vX.Y.Z or vX.Y.Z-rc.N", ptr)
	}
	flavor, err := repo.ReadEnv(filepath.Join(r, "flavors", "forever", "versions.env"))
	if err != nil {
		t.Fatal(err)
	}
	if got := flavor["BNETSERVER_TAG"]; !finalTag.MatchString(got) {
		t.Errorf("flavors/forever/versions.env BNETSERVER_TAG=%q: want a final release, vX.Y.Z", got)
	}
	checked := 0
	for _, env := range repo.Glob(filepath.Join(r, "realms", "*", "*", "realm.env")) {
		settings, err := repo.ReadEnv(env)
		if err != nil {
			t.Fatal(err)
		}
		if f := settings["FLAVOR"]; f != "" && f != "forever" {
			continue // an upstream flavor's realm runs its own image
		}
		group := filepath.Base(filepath.Dir(filepath.Dir(env)))
		want := live
		if strings.HasSuffix(group, "-ptr") {
			want = ptr
		}
		versions, err := repo.ReadEnv(filepath.Join(filepath.Dir(env), "versions.env"))
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"WORLDSERVER_TAG", "WORLDSERVER_INIT_TAG"} {
			if versions[key] != want {
				t.Errorf("%s: %s=%s, want %s", filepath.Dir(env), key, versions[key], want)
			}
		}
		if got := versions["BOT_BRIDGE_TAG"]; !anyTag.MatchString(got) {
			t.Errorf("%s: BOT_BRIDGE_TAG=%q, want a release, vX.Y.Z or vX.Y.Z-rc.N", filepath.Dir(env), got)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no forever example realm checked")
	}
}
