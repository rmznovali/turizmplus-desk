package main

import (
	"testing"

	"golang.org/x/mod/semver"
)

func TestMigListIsOrdered(t *testing.T) {
	for i := 1; i < len(migList); i++ {
		if semver.Compare(migList[i-1].version, migList[i].version) >= 0 {
			t.Fatalf("%s must sort before %s", migList[i-1].version, migList[i].version)
		}
	}
}

func TestForkMigrationSortsBetweenUpstreamReleases(t *testing.T) {
	if semver.Compare("v2.10.0-rc.3.tp.1", "v2.10.0-rc.3") != 1 || semver.Compare("v2.10.0-rc.3.tp.1", "v2.10.0-rc.4") != -1 {
		t.Fatal("v2.10.0-rc.3.tp.1 must sort after upstream rc.3 and before rc.4")
	}
	for i, m := range migList {
		if m.version == "v2.10.0-rc.3" {
			if i+1 >= len(migList) || migList[i+1].version != "v2.10.0-rc.3.tp.1" {
				t.Fatal("v2.10.0-rc.3.tp.1 must sit immediately after v2.10.0-rc.3 in migList")
			}
			return
		}
	}
	t.Fatal("v2.10.0-rc.3 missing from migList")
}
