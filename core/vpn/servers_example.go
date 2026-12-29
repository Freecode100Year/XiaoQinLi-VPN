//go:build !xqlservers

package vpn

// Placeholder servers (2001:db8::/32 is reserved for documentation): nothing answers there.
var builtinServers = []Server{
	{Name: "示例 1", Seed: "00000000-0000-4000-8000-000000000001", Prefix: "2001:db8:1::/64",
		Fixed: "2001:db8:1::1", Port: 2096, SNI: "www.example.com",
		PublicKey: "IAbft5UIPBV2SOHjOSBcZq4uXEDNJifYG5xBF946r0M", ShortID: "0123456789abcdef"},
	{Name: "示例 2", Seed: "00000000-0000-4000-8000-000000000002", Prefix: "2001:db8:2::/64",
		Fixed: "2001:db8:2::1", Port: 2096, SNI: "www.example.com",
		PublicKey: "h-qnYTy0BAAMOgvYLGExOHr3L_W1wTK3E96iu2SIGfs", ShortID: "fedcba9876543210"},
}

// Placeholder key for the server list (directory.go); the release key is in servers_real.go.
var directorySecret = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
