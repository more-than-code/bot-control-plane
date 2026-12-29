// Package scripts holds the scripts of the relay's server and of its hosts,
// for the page that shows them. A value between @ signs is filled in there.
package scripts

import _ "embed"

//go:embed server-start.sh
var ServerStart string

//go:embed host-setup.sh
var HostSetup string

//go:embed host-remove.sh
var HostRemove string
