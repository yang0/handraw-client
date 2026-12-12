//go:build !windows

package main

import (
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/store"
)

func openStorage(bool) (*store.DB, func(), error) {
	db, e := store.Open(appdir.DBPath())
	return db, func() {}, e
}
