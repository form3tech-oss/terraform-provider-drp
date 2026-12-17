package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"gitlab.com/rackn/terraform-provider-drpv4/drpv4"
)

// providerAddress is the registry source address consumers use for this
// provider. terraform-plugin-framework refuses to serve without it.
const providerAddress = "terraform.management.form3.tech/infrastructure/form3-drp"

// Set by goreleaser at link time.
var (
	version = "dev"
	commit  = ""
)

// serveOpts builds the options the provider is served with.
func serveOpts(debug bool) providerserver.ServeOpts {
	return providerserver.ServeOpts{
		Address: providerAddress,
		Debug:   debug,
	}
}

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "set to true to run the provider with debug logging")
	flag.Parse()

	if debug {
		log.Printf("terraform-provider-drp version=%s commit=%s", version, commit)
	}

	err := providerserver.Serve(context.Background(), drpv4.NewProvider(version), serveOpts(debug))
	if err != nil {
		log.Fatal(err.Error())
	}
}
