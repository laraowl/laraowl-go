// Configure LaraOwl before the application builds its service providers.
package main

import (
	"log"

	owlweb "github.com/laraowl/laraowl-go/laravel"
	framework "go.laravel.com"
)

func main() {
	var options framework.Options
	if err := owlweb.InstallFromEnv(&options); err != nil {
		log.Print(err)
	}
	// Pass options to your Laravel Go application builder.
}
