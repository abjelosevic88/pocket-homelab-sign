package server

import "github.com/go-chi/chi/v5"

// publicRoutes are the signing pages' API: no account, the link is the key.
func (s *Server) publicRoutes(r chi.Router) {}
