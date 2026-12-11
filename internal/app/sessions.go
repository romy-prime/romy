package app

import (
	"errors"

	"romy/internal/sessions"
)

func (s *Service) ListSessions(limit int) ([]sessions.SessionSummary, error) {
	if s == nil || s.Sessions == nil {
		return nil, errors.New("session store is not initialized")
	}
	return s.Sessions.List(limit)
}

func (s *Service) CreateSession(in sessions.CreateInput) (sessions.SessionDetail, error) {
	if s == nil || s.Sessions == nil {
		return sessions.SessionDetail{}, errors.New("session store is not initialized")
	}
	return s.Sessions.Create(in)
}

func (s *Service) GetSession(id string) (sessions.SessionDetail, bool, error) {
	if s == nil || s.Sessions == nil {
		return sessions.SessionDetail{}, false, errors.New("session store is not initialized")
	}
	return s.Sessions.Get(id)
}

func (s *Service) UpdateSession(id string, in sessions.UpdateInput) (sessions.SessionDetail, error) {
	if s == nil || s.Sessions == nil {
		return sessions.SessionDetail{}, errors.New("session store is not initialized")
	}
	return s.Sessions.Update(id, in)
}

func (s *Service) DeleteSession(id string) error {
	if s == nil || s.Sessions == nil {
		return errors.New("session store is not initialized")
	}
	return s.Sessions.Delete(id)
}

func (s *Service) AppendSessionMessages(sessionID string, messages []sessions.AppendMessageInput) (sessions.SessionDetail, error) {
	if s == nil || s.Sessions == nil {
		return sessions.SessionDetail{}, errors.New("session store is not initialized")
	}
	detail, err := s.Sessions.AppendMessages(sessionID, messages)
	if err == nil {
		if eng := s.memoryEngine(); eng != nil {
			for _, m := range messages {
				if m.Role == "user" || m.Role == "assistant" {
					eng.RecordTurn(sessionID, m.Role, m.Content, m.Meta)
				}
			}
		}
	}
	return detail, err
}
