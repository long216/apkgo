package desktop

import "fmt"

const persistenceWarning = "任务记录保存失败，已停止后续上传。部分提交结果可能尚未保存；请恢复磁盘或目录权限，并核对商店实际结果后再重试。"

// Call while holding mu. Preserve known remote successes in memory and retry
// their persistence; a storage failure must never silently permit more uploads.
func (s *Service) persistJobLocked(j *Job) error {
	if j == s.preflight {
		return nil
	}
	if err := s.db.saveJob(*j); err != nil {
		j.PersistenceError = persistenceWarning
		if s.pendingWrites == nil {
			s.pendingWrites = map[string]bool{}
		}
		s.pendingWrites[j.ID] = true
		if s.cancel != nil {
			s.cancel()
		}
		s.notify("job.changed", j.ID)
		return fmt.Errorf("任务记录保存失败，请检查磁盘空间和数据目录权限")
	}
	delete(s.pendingWrites, j.ID)
	return nil
}

func (s *Service) flushPendingLocked() error {
	for id := range s.pendingWrites {
		if err := s.persistJobLocked(s.jobs[id]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) FlushPendingWrites() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushPendingLocked()
}
