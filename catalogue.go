package main

import "strings"

// Our short runtime ids (as maizehost.yaml and init take them) and the names the API knows them by. Anything not
// here (a name such as "Node.js 20", or a code from the console's list such as node-js-20) is sent as written.
var runtimeNames = map[string]string{
	"nodejs20":   "Node.js 20",
	"node20":     "Node.js 20",
	"nodejs18":   "Node.js 18",
	"node18":     "Node.js 18",
	"python3.12": "Python 3.12",
	"python3.11": "Python 3.11",
	"python3.10": "Python 3.10",
	"python3.9":  "Python 3.9",
	"java21":     "Java 21",
	"java17":     "Java 17",
	"java11":     "Java 11",
	"dotnet8":    ".NET 8",
	"dotnet6":    ".NET 6",
	"ruby3.3":    "Ruby 3.3",
	"ruby3.2":    "Ruby 3.2",
	"custom":     "Custom runtime",
}

// Our size words and the API's size codes. Anything else (a code from the console's list) is sent as written.
var sizeCodes = map[string]string{
	"tiny":    "tiny-function",    // 128 MB
	"small":   "small-function",   // 256 MB
	"medium":  "medium-function",  // 512 MB
	"large":   "large-function",   // 1 GB
	"x-large": "x-large-function", // 2 GB
	"xlarge":  "x-large-function",
}

func runtimeForAPI(runtime string) string {
	if name, ok := runtimeNames[strings.ToLower(strings.TrimSpace(runtime))]; ok {
		return name
	}
	return runtime
}

func sizeForAPI(size string) string {
	if code, ok := sizeCodes[strings.ToLower(strings.TrimSpace(size))]; ok {
		return code
	}
	return size
}
