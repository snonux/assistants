package api

import (
	"errors"
	"io/fs"
	"path"
	"strings"
)

// Tool outputs include browser downloads, images, research, copies of
// attachments and ordinary files the user asked the bot to create.
// Never treat session trees or runtime dotfiles as arbitrary documents.
func workspacePath(name string) bool {
	if !fs.ValidPath(name) || name == "MEMORY.md" || memoryNameRE.MatchString(name) || strings.Contains(name, ".tmp-") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || strings.ContainsAny(part, "\\\x00") {
			return false
		}
	}
	first, _, _ := strings.Cut(name, "/")
	return first != "sessions"
}

// workspaceKeys lists the files of a bot. A directory the server cannot
// list is given as a key itself: reading that fails too, so it is counted
// as deferred. The bot owns these directories and may close one at any
// time, which must not end the replication of everything else.
func (d ReplicaFiles) workspaceKeys(id string) ([]string, error) {
	root, err := d.Server.HomeRoot.OpenRoot(path.Join("bots", id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var keys []string
	err = fs.WalkDir(root.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			if name == "." {
				return err
			}
			keys = append(keys, "file/"+id+"/"+name)
			return fs.SkipDir
		}
		if name == "." {
			return nil
		}
		if !workspacePath(name) {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if e.Type().IsRegular() {
			keys = append(keys, "file/"+id+"/"+name)
		}
		return nil
	})
	return keys, err
}
