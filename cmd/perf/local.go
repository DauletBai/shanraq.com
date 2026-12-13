package main

import "flag"

var compareHTTP = flag.Bool("compare-http", false, "compare one JSON route with net/http")

// Comparison and database runs supply this function in temporary modules.
func targets() []target {
	if *compareHTTP {
		return jsonPair()
	}
	return []target{local()}
}
