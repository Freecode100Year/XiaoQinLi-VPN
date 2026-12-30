//go:build xqlservers

package vpn

import (
	"context"
	"testing"
	"time"
)

// TestLiveDirectorySources asks every real source for the published list (needs the net).
//
//	go test -tags xqlservers -run LiveDirectory ./vpn
func TestLiveDirectorySources(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the net")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	check := func(name string, recs []string, err error) {
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		for _, r := range recs {
			if d, err := ParseDirectory(r); err == nil {
				t.Logf("%s: ok, issued %s", name, time.Unix(d.Issued, 0).UTC().Format(time.RFC3339))
				return
			}
		}
		t.Errorf("%s: no valid list in %d answers", name, len(recs))
	}
	recs, err := dnsRecord(ctx, DirectoryName, lookupSystemTXT)
	check("system DNS", recs, err)
	for _, u := range dohServers {
		u := u
		recs, err := dnsRecord(ctx, DirectoryName, func(ctx context.Context, name string) ([]string, error) {
			return lookupDoH(ctx, dirClient, u, name)
		})
		check(u, recs, err)
		// The pieces alone must work too (for resolvers that drop the long record).
		recs, err = dnsRecord(ctx, DirectoryName, func(ctx context.Context, name string) ([]string, error) {
			if name == DirectoryName {
				return nil, nil
			}
			return lookupDoH(ctx, dirClient, u, name)
		})
		check(u+" (pieces)", recs, err)
	}
	for _, u := range directoryURLs {
		recs, err := fetchRecord(ctx, dirClient, u)
		check(u, recs, err)
	}
}
