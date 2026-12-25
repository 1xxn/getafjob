package web

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
	"github.com/1xxn/getafjob/internal/web/views"
)

// MaxUpload is the body limit of the upload route: one document plus the form fields.
const MaxUpload = profile.MaxDocument + 64<<10

func (s *Server) documentRows(ctx context.Context, u *identity.User) ([]views.DocumentRow, error) {
	if s.Documents == nil {
		return nil, nil
	}
	docs, err := s.Documents.List(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	rows := make([]views.DocumentRow, len(docs))
	for i, d := range docs {
		rows[i] = views.DocumentRow{ID: d.ID.String(), Name: d.Name, Kind: d.Kind, Size: views.Size(ctx, d.Size),
			Created: views.Since(ctx, d.CreatedAt), Label: d.Label, Language: d.Language, Focus: strings.Join(d.Focus, ", ")}
	}
	return rows, nil
}

// readUpload streams the multipart body: the kind field and one file, kept in memory (no temporary files).
func readUpload(r *http.Request) (kind, name string, data []byte, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return "", "", nil, profile.ErrFileType
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", nil, profile.ErrFileTooLarge
		}
		switch part.FormName() {
		case "kind":
			b, err := io.ReadAll(io.LimitReader(part, 32))
			if err != nil {
				return "", "", nil, err
			}
			kind = string(b)
		case "file":
			if data != nil {
				return "", "", nil, profile.ErrFileType // one file per upload
			}
			name = part.FileName()
			data, err = io.ReadAll(io.LimitReader(part, profile.MaxDocument+1))
			if err != nil {
				return "", "", nil, profile.ErrFileTooLarge
			}
			if len(data) > profile.MaxDocument {
				return "", "", nil, profile.ErrFileTooLarge
			}
		}
		_ = part.Close()
	}
	return kind, name, data, nil
}

// documentUpload stores a file; a CV also fills the empty fields of the profile.
func (s *Server) documentUpload(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	kind, name, data, err := readUpload(r)
	var doc profile.Document
	if err == nil {
		doc, err = s.Documents.Upload(r.Context(), u.ID, kind, name, data)
	}
	switch {
	case err == nil && doc.Kind == profile.KindCV && s.Importer != nil:
		s.readCV(w, r, u, doc.ID)
	case err == nil:
		s.documentDone(w, r, "flash.documents.uploaded")
	case errors.Is(err, profile.ErrFileTooLarge):
		s.meInvalid(w, r, u, http.StatusRequestEntityTooLarge, uploadErrorKey(err))
	case uploadErrorKey(err) != "":
		s.meInvalid(w, r, u, http.StatusUnprocessableEntity, uploadErrorKey(err))
	default:
		s.failed(w, r, u, err)
	}
}

func (s *Server) documentDone(w http.ResponseWriter, r *http.Request, key string) {
	s.flash(w, key)
	http.Redirect(w, r, "/me#documents", http.StatusSeeOther)
}

// documentRead fills the empty fields of the profile from a CV once more.
func (s *Server) documentRead(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, ok := docID(r)
	if !ok || s.Importer == nil {
		s.notFound(w, r, u)
		return
	}
	s.readCV(w, r, u, id)
}

// readCV fills what is still empty from a CV; nothing the user entered changes.
func (s *Server) readCV(w http.ResponseWriter, r *http.Request, u *identity.User, id uuid.UUID) {
	_, filled, err := s.Importer.Import(r.Context(), u.ID, id)
	switch {
	case err == nil && filled:
		s.documentDone(w, r, "flash.documents.read")
	case err == nil:
		s.documentDone(w, r, "flash.documents.known")
	case errors.Is(err, profile.ErrNotFound):
		s.notFound(w, r, u)
	case errors.Is(err, cvimport.ErrLocked): // the file is stored all the same
		s.documentDone(w, r, "flash.documents.locked")
	case errors.Is(err, cvimport.ErrNoText), errors.Is(err, profile.ErrFileType), errors.Is(err, profile.ErrFileTooLarge):
		s.documentDone(w, r, "flash.documents.unread_failed")
	default:
		s.failed(w, r, u, err)
	}
}

func docID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	return id, err == nil
}

// documentDownload sends a file as an attachment; it is never rendered in the page's origin.
func (s *Server) documentDownload(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, ok := docID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	d, data, err := s.Documents.Read(r.Context(), u.ID, id)
	if errors.Is(err, profile.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", d.Mime)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	_, _ = w.Write(data) //nolint:gosec // G705: the user's own file, type from its content, sent as an attachment under a sandbox CSP
}

func (s *Server) documentVariant(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, ok := docID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	err := s.Documents.SetVariant(r.Context(), u.ID, id, r.PostFormValue("label"), r.PostFormValue("language"), profile.Lines(r.PostFormValue("focus")))
	switch {
	case err == nil:
		s.documentDone(w, r, "flash.saved")
	case errors.Is(err, profile.ErrNotFound):
		s.notFound(w, r, u)
	case errors.Is(err, profile.ErrVariant):
		s.meInvalid(w, r, u, http.StatusUnprocessableEntity, "me.invalid")
	default:
		s.failed(w, r, u, err)
	}
}

func (s *Server) documentDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, ok := docID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	err := s.Documents.Delete(r.Context(), u.ID, id)
	switch {
	case err == nil:
		s.documentDone(w, r, "flash.documents.deleted")
	case errors.Is(err, profile.ErrNotFound):
		s.notFound(w, r, u)
	default:
		s.failed(w, r, u, err)
	}
}

// uploadErrorKey says why a file was refused; empty for any other error.
func uploadErrorKey(err error) string {
	switch {
	case errors.Is(err, profile.ErrFileTooLarge):
		return "document.error.size"
	case errors.Is(err, profile.ErrTooManyFiles):
		return "document.error.count"
	case errors.Is(err, profile.ErrFileType):
		return "document.error.type"
	}
	return ""
}
