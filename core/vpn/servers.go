package vpn

// The real servers are not in the public code: servers_real.go (build tag xqlservers) is
// generated from a private file by tools/gen_servers.py when the apps are built for
// release. Without it, servers_example.go supplies placeholder servers (documentation
// addresses), so everything still builds and the tests run.

// Server is one VPN server. Its entry address changes every day at 16:00 New York time
// (see rotate.go); Fixed always answers as well.
type Server struct {
	Name      string // shown to the user
	Seed      string // rotation seed, shared with the UltraLightBrowser line on that server
	Prefix    string // the /64 the daily addresses come from
	Fixed     string
	Port      int
	SNI       string
	PublicKey string
	ShortID   string
	Tag       string `json:",omitempty"` // rotation formula; "" = "ulb-line-v3" (shared with UltraLightBrowser)
}

// Servers() is in directory.go: a signed list from the net can replace builtinServers.
