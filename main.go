// terraform-provider-cloudfucker exposes OpenTofu provider functions that build
// Cloudflare API token permission groups and resource maps, plus provider
// functions and data sources for the public Cloudflare IP ranges. It registers
// no managed resources and never creates or modifies Cloudflare tokens.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/geektr-cloud/terraform-provider-cloudfucker/internal/provider"
)

// version is overridden at build time with
// -ldflags "-X main.version=<version>".
var version = "dev"

func main() {
	var debug bool

	flag.BoolVar(&debug, "debug", false, "run the provider with debugger support")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.opentofu.org/geektr-cloud/cloudfucker",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err.Error())
	}
}
