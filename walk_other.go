//go:build !windows

package main

import "os"

// listDir lists the subfolders and media files of a folder (unsorted); symbolic links to folders are not followed;
// mod times take a stat per file, only read if mtime is set
func listDir(path string, mtime bool) (dirs []string, files []dirFile, err error) {
	d, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	entries, err := d.ReadDir(-1)
	d.Close()
	if err != nil {
		return nil, nil, err
	}

	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			dirs = append(dirs, name)
		} else if cType, ok := fileFormats[normExt(name)]; ok {
			f := dirFile{name: name, cType: cType, mod: modUnknown}
			if mtime {
				f.mod = 0
				if fi, err := os.Stat(path + "/" + name); err == nil { // the target's mod time for links
					f.mod = fi.ModTime().Unix()
				}
			}
			files = append(files, f)
		}
	}
	return dirs, files, nil
}
