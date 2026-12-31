// geoassets shrinks the full geoip.dat / geosite.dat down to only the categories the app
// routes on (mainland China and private ranges), so the APK carries ~2 MB instead of ~29 MB.
//
//	geoassets ip   full-geoip.dat    out-geoip.dat     keep CN, PRIVATE
//	geoassets site full-geosite.dat  out-geosite.dat   keep CN, GEOLOCATION-CN, PRIVATE
//
// See tools/update_geoassets.sh, which downloads the full files and runs this.
package main

import (
	"fmt"
	"os"

	"github.com/xtls/xray-core/common/geodata"
	"google.golang.org/protobuf/proto"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: geoassets ip|site <in.dat> <out.dat>")
		os.Exit(2)
	}
	kind, src, dst := os.Args[1], os.Args[2], os.Args[3]
	b, err := os.ReadFile(src)
	check(err)

	var nb []byte
	switch kind {
	case "ip":
		keep := map[string]bool{"CN": true, "PRIVATE": true}
		var in, out geodata.GeoIPList
		check(proto.Unmarshal(b, &in))
		for _, e := range in.Entry {
			if keep[e.Code] {
				out.Entry = append(out.Entry, e)
			}
		}
		nb, err = proto.Marshal(&out)
		check(err)
		report("geoip", len(in.Entry), len(out.Entry), len(b), len(nb))
	case "site":
		keep := map[string]bool{"CN": true, "GEOLOCATION-CN": true, "PRIVATE": true}
		var in, out geodata.GeoSiteList
		check(proto.Unmarshal(b, &in))
		for _, e := range in.Entry {
			if keep[e.Code] {
				out.Entry = append(out.Entry, e)
			}
		}
		nb, err = proto.Marshal(&out)
		check(err)
		report("geosite", len(in.Entry), len(out.Entry), len(b), len(nb))
	default:
		fmt.Fprintln(os.Stderr, "first argument must be ip or site")
		os.Exit(2)
	}
	check(os.WriteFile(dst, nb, 0o644))
}

func report(name string, inN, outN, inB, outB int) {
	fmt.Printf("%s: %d -> %d categories, %d -> %d bytes\n", name, inN, outN, inB, outB)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
