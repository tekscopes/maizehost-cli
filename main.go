// maizehost: deploy and manage MaizeHost functions from a laptop or a pipeline, driven by a maizehost.yaml in the repo
// and a workspace access token (mzh_…), through the /v1 API.
//
// Auth: --token, else MAIZEHOST_TOKEN, else the token stored by `maizehost login`. API: --api, else MAIZEHOST_API,
// else the address stored with the login, else https://api.maizehost.com/v1.
//
// Exit codes: 0 ok, 1 refused or failed, 2 usage or config error.
package main

import (
	"context"
	"os"
	"os/signal"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := newApp().run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}
