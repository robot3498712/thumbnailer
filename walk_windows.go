package main

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var findFirstFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("FindFirstFileExW")

const (
	findExInfoBasic       = 1 // no 8.3 names
	findExSearchNameMatch = 0
	findFirstExLargeFetch = 2
	reparseNameSurrogate  = 0x20000000 // tag bit of symbolic links and junctions
)

// listDir lists the subfolders and media files of a folder. FindFirstFileExW is considerably faster than
// os.ReadDir (which queries the volume per folder) and carries the mod time (no stat per file, except for links: if mtime is set).
// As with os.ReadDir, symbolic links and junctions to folders are not followed.
func listDir(path string, mtime bool) (dirs []string, files []dirFile, err error) {
	pattern := longPath(path)
	if !strings.HasSuffix(pattern, `\`) {
		pattern += `\`
	}
	p, err := syscall.UTF16PtrFromString(pattern + "*")
	if err != nil {
		return nil, nil, err
	}

	var fd syscall.Win32finddata
	h, _, e := findFirstFileEx.Call(uintptr(unsafe.Pointer(p)), findExInfoBasic, uintptr(unsafe.Pointer(&fd)), findExSearchNameMatch, 0, findFirstExLargeFetch)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return nil, nil, e
	}
	defer syscall.FindClose(syscall.Handle(h))

	for {
		name := syscall.UTF16ToString(fd.FileName[:])
		reparse := fd.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
		if fd.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0 && !(reparse && fd.Reserved0&reparseNameSurrogate != 0) {
			if name != "." && name != ".." {
				dirs = append(dirs, name)
			}
		} else if cType, ok := fileFormats[normExt(name)]; ok {
			f := dirFile{name: name, cType: cType}
			f.mod = fd.LastWriteTime.Nanoseconds() / 1e9
			if reparse { // link: the target's mod time
				f.mod = modUnknown
				if mtime {
					f.mod = 0
					if fi, err := os.Stat(path + `\` + name); err == nil {
						f.mod = fi.ModTime().Unix()
					}
				}
			}
			files = append(files, f)
		}

		if err := syscall.FindNextFile(syscall.Handle(h), &fd); err != nil {
			if err == syscall.ERROR_NO_MORE_FILES {
				return dirs, files, nil
			}
			return nil, nil, err
		}
	}
}

// longPath adds the extended-length prefix to paths beyond MAX_PATH (os does so internally)
func longPath(path string) string {
	switch {
	case len(path) < 248 || strings.HasPrefix(path, `\\?\`):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}
