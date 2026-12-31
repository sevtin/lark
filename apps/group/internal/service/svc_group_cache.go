package service

import "lark/apps/internal/socialcache"

func (s *groupService) scheduleCacheDelete(ticket string) {
	socialcache.ScheduleDelete(s.cache, "group", ticket)
}
