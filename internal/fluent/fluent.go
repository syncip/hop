// Package fluent holds the Windows 11 look shared by all hop pages: the web UI in
// the windows of the desktop client and the client's own settings page.
package fluent

import _ "embed"

// CSS applies below <html class="win">, which the desktop client sets (see winui).
//
//go:embed fluent.css
var CSS string
