package main

import (
	"slices"
	"testing"

	"github.com/rs/zerolog"

	"github.com/Edison-Watch/message-mcp/internal/networks"
)

// Instagram and Messenger run locally, and on a hosted server only with
// --local-networks; --networks still picks among what may run.
func TestSelectNetworks(t *testing.T) {
	all := networks.All()
	run := func(only string, hosted, localNets bool) []string {
		var out []string
		for _, d := range selectNetworks(all, only, hosted, localNets, zerolog.Nop()) {
			out = append(out, d.ID)
		}
		return out
	}
	local, hosted, hostedWith := run("", false, false), run("", true, false), run("", true, true)
	for _, d := range all {
		if !slices.Contains(local, d.ID) || !slices.Contains(hostedWith, d.ID) {
			t.Errorf("%s missing locally (%v) or with --local-networks (%v)", d.ID, local, hostedWith)
		}
		if slices.Contains(hosted, d.ID) == d.LocalOnly {
			t.Errorf("%s: on a hosted server = %v, local only = %v", d.ID, slices.Contains(hosted, d.ID), d.LocalOnly)
		}
	}
	for _, id := range []string{"instagram", "messenger"} {
		if slices.ContainsFunc(all, func(d networks.Def) bool { return d.ID == id && !d.LocalOnly }) {
			t.Errorf("%s is not local only", id)
		}
	}
	if !slices.Contains(hosted, "line") {
		t.Errorf("line does not run on a hosted server: %v", hosted)
	}
	if got := run("messenger,whatsapp", true, false); !slices.Equal(got, []string{"whatsapp"}) {
		t.Errorf("hosted, --networks messenger,whatsapp: got %v", got)
	}
	if got := run("messenger,whatsapp", true, true); !slices.Equal(got, []string{"whatsapp", "messenger"}) {
		t.Errorf("hosted, --networks messenger,whatsapp --local-networks: got %v", got)
	}
}
