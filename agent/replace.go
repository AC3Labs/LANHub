package main

// POST /api/replace gives a finished file the name of an existing one in a
// single step, so a sync never has a moment with neither the old nor the new.

import (
	"net/http"
	"os"
)

func handleReplace(w http.ResponseWriter, r *http.Request) {
	var body transferBody
	if err := decodeBody(r, &body); err != nil {
		writeError(w, 400, "invalid request body.")
		return
	}
	source, err := resolveEntry(body.Source)
	if err != nil {
		handleErr(w, err)
		return
	}
	destination, err := resolveEntry(body.Destination)
	if err != nil {
		handleErr(w, err)
		return
	}
	if info, err := os.Lstat(source); err != nil || !info.Mode().IsRegular() {
		writeError(w, 404, source+" is not a file.")
		return
	}
	if info, err := os.Lstat(destination); err == nil && info.IsDir() {
		writeError(w, 409, destination+" is a folder.")
		return
	}
	if err := fsRename(source, destination); err != nil {
		writeError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, toEntry(destination))
}
