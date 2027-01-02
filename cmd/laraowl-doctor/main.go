package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/laraowl/laraowl-go"
	"maps"
	"os"
	"slices"
	"strings"
)

func main() {
	test := flag.Bool("test", false, "Check authentication without submitting events")
	report := flag.Bool("report", false, "Print shareable JSON")
	machine := flag.Bool("json", false, "Print JSON")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	r := laraowl.DoctorFromEnv(context.Background(), *test)
	code := 0
	if *machine || *report {
		if json.NewEncoder(os.Stdout).Encode(r) != nil {
			os.Exit(1)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(r)) {
		if strings.HasPrefix(key, "problem_") {
			code = 1
		}
		if !*machine && !*report {
			fmt.Printf("%s: %v\n", strings.ReplaceAll(key, "_", " "), r[key])
		}
	}
	os.Exit(code)
}
