package storage

import "github.com/ebitengine/purego"

func library() (uintptr, error) { return purego.Dlopen("libsqlite3.so.0", purego.RTLD_NOW) }
