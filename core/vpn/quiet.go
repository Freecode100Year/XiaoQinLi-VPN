package vpn

import xlog "github.com/xtls/xray-core/common/log"

type quiet struct{}

func (quiet) Handle(xlog.Message) {}

// Xray writes notices (such as "VMess is deprecated") to standard output while reading
// configs, where the app reads our result lines. Running instances set their own log.
func init() { xlog.RegisterHandler(quiet{}) }
