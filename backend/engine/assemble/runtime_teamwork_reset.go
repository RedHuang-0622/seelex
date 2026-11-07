package assemble

import "github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"

func teamworkSessionResetter(backend *TeamworkBackend, fallback teamwork.SessionResetter) teamwork.SessionResetter {
	if backend != nil && backend.Sessions != nil {
		return backend.Sessions
	}
	return fallback
}
