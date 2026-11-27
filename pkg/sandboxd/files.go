package sandboxd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"tiga-bot/pkg/sandboxd/api"
)

// defaultFileMode is the mode of a written file when the request names none.
const defaultFileMode = 0o644

// requestPath returns the cleaned absolute path of the request, or writes the 400.
func requestPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	p := r.URL.Query().Get("path")
	if p == "" || !filepath.IsAbs(p) {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "path must be an absolute path")
		return "", false
	}
	return filepath.Clean(p), true
}

// writeFSError maps a filesystem error to a reply.
func writeFSError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		writeError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
	case errors.Is(err, syscall.ENOTDIR):
		writeError(w, http.StatusBadRequest, api.CodeNotADirectory, err.Error())
	case errors.Is(err, syscall.EISDIR):
		writeError(w, http.StatusBadRequest, api.CodeIsADirectory, err.Error())
	case errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EEXIST):
		writeError(w, http.StatusConflict, api.CodeConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, api.CodeInternal, err.Error())
	}
}

func fileInfo(path string, st fs.FileInfo) api.FileInfo {
	typ := api.TypeFile
	if st.IsDir() {
		typ = api.TypeDir
	}
	return api.FileInfo{
		Path:    path,
		Name:    filepath.Base(path),
		Type:    typ,
		Size:    st.Size(),
		Mode:    fmt.Sprintf("%04o", st.Mode().Perm()),
		ModTime: st.ModTime().UTC(),
	}
}

func (s *Server) statFile(w http.ResponseWriter, r *http.Request) {
	path, ok := requestPath(w, r)
	if !ok {
		return
	}
	st, err := os.Stat(path)
	if err != nil {
		writeFSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, fileInfo(path, st))
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	path, ok := requestPath(w, r)
	if !ok {
		return
	}
	st, err := os.Stat(path)
	if err != nil {
		writeFSError(w, err)
		return
	}
	if !st.IsDir() {
		writeError(w, http.StatusBadRequest, api.CodeNotADirectory, "not a directory: "+path)
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		writeFSError(w, err)
		return
	}
	list := api.FileList{Entries: make([]api.FileInfo, 0, len(entries))}
	for _, e := range entries {
		child := filepath.Join(path, e.Name())
		// Follow a link to say what it points at; describe a broken link itself.
		cst, err := os.Stat(child)
		if err != nil {
			if cst, err = os.Lstat(child); err != nil {
				continue // Removed while we were listing.
			}
		}
		list.Entries = append(list.Entries, fileInfo(child, cst))
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request) {
	path, ok := requestPath(w, r)
	if !ok {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeFSError(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeFSError(w, err)
		return
	}
	if st.IsDir() {
		writeError(w, http.StatusBadRequest, api.CodeIsADirectory, "is a directory: "+path)
		return
	}
	// The bytes as they are: no sniffing, no transformation.
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// writeFile stores the request body at path. It writes a temporary file next
// to the target and renames it, so a reader never sees half a file and a
// failed upload leaves the old content in place. Missing parents are created.
func (s *Server) writeFile(w http.ResponseWriter, r *http.Request) {
	path, ok := requestPath(w, r)
	if !ok {
		return
	}
	mode := fs.FileMode(defaultFileMode)
	if raw := r.URL.Query().Get("mode"); raw != "" {
		v, err := strconv.ParseUint(raw, 8, 32)
		if err != nil || v > 0o7777 {
			writeError(w, http.StatusBadRequest, api.CodeBadRequest, "mode must be octal permission bits, for example 0644")
			return
		}
		mode = fs.FileMode(v)
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		writeError(w, http.StatusBadRequest, api.CodeIsADirectory, "is a directory: "+path)
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeFSError(w, err)
		return
	}
	tmp, err := os.CreateTemp(dir, ".sandboxd-upload-*")
	if err != nil {
		writeFSError(w, err)
		return
	}
	defer os.Remove(tmp.Name()) // No effect after the rename.
	size, err := io.Copy(tmp, r.Body)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		writeFSError(w, err)
		return
	}
	info := api.FileInfo{Path: path, Name: filepath.Base(path), Type: api.TypeFile, Size: size, Mode: fmt.Sprintf("%04o", mode.Perm())}
	if st, err := os.Stat(path); err == nil {
		info = fileInfo(path, st)
	}
	writeJSON(w, http.StatusOK, info)
}

// deleteFile removes a file or an empty directory; recursive=true removes a
// directory with its content.
func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	path, ok := requestPath(w, r)
	if !ok {
		return
	}
	if path == "/" {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "refusing to delete /")
		return
	}
	if _, err := os.Lstat(path); err != nil {
		writeFSError(w, err)
		return
	}
	var err error
	if recursive, _ := strconv.ParseBool(r.URL.Query().Get("recursive")); recursive {
		err = os.RemoveAll(path)
	} else {
		err = os.Remove(path)
	}
	if err != nil {
		writeFSError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
