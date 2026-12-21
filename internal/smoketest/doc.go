// Package smoketest tries a built spiffa as the person does who just got it:
// the one program, outside any checkout, with a home that has nothing in it.
// Its test is behind the build tag smoke, as it needs that program:
//
//	SPIFFA_SMOKE_BIN=dist/spiffa-linux-amd64 go test -tags smoke ./internal/smoketest -v
//
// A path that is not absolute is from the root of the checkout. Two more
// variables add what takes longer, or changes the machine:
//
//   - SPIFFA_SMOKE_SETUP=1 adds spiffa setup, which downloads the tools'
//     packages and, where Playwright's cache has none, the headless Chromium;
//     everything that makes thumbnails must then work.
//   - SPIFFA_SMOKE_SERVICE=1 adds spiffa install and uninstall, for the user
//     the test runs as, with the standard home and port. It is for a machine
//     that is thrown away after it, and runs only with CI=true too.
package smoketest
