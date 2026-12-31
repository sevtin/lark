package service

import "lark/apps/internal/socialcache"

func (s *friendService) scheduleCacheDelete(ticket string) {
	socialcache.ScheduleDelete(s.cache, "friend", ticket)
}
