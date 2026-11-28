package storage

import "github.com/ebitengine/purego"

func library() (uintptr, error) { return purego.Dlopen("/usr/lib/libsqlite3.dylib", purego.RTLD_NOW) }
