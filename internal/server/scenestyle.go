package server

import (
	"net/http"
)

// sceneStyle answers the scene style ?name= of the project ?project=, as
// its allowed settings hold it; with no name, the one style the project
// allows, else {}. A project with no allowed settings, or no project, is
// {}; a name the project does not allow is a 404 that names its styles.
func (s *Server) sceneStyle(w http.ResponseWriter, r *http.Request) error {
	style, err := s.svc.SceneStyle(r.Context(), projectOf(r), r.URL.Query().Get("name"))
	if err != nil {
		return err
	}
	send(w, http.StatusOK, style, "application/json; charset=utf-8")
	return nil
}
