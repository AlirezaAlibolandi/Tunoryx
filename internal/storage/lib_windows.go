package storage

import "golang.org/x/sys/windows"

func library() (uintptr, error) {
	dll, err := windows.LoadLibraryEx("winsqlite3.dll", 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	return uintptr(dll), err
}
