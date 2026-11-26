// terraform-provider-cloudfucker exposes one OpenTofu provider function,
// provider::cloudfucker::add(a, b), which returns the sum of two numbers. The
// provider has no HCL configuration, resources, data sources or ephemeral
// resources.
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
