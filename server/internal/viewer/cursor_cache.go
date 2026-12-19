package viewer

type cachedCursorImg struct {
	PNG  string
	HotX int
	HotY int
}

const maxViewerCursorCache = 64

func (s *Session) putCursorCache(hash string, img cachedCursorImg) {
	if hash == "" {
		return
	}
	s.cursorCacheMu.Lock()
	defer s.cursorCacheMu.Unlock()
	if s.cursorCache == nil {
		s.cursorCache = make(map[string]cachedCursorImg, maxViewerCursorCache)
	}
	if _, exists := s.cursorCache[hash]; exists {
		s.cursorCache[hash] = img
		for i, k := range s.cursorOrder {
			if k == hash {
				s.cursorOrder = append(append(s.cursorOrder[:i], s.cursorOrder[i+1:]...), hash)
				break
			}
		}
		return
	}
	if len(s.cursorOrder) >= maxViewerCursorCache {
		evict := s.cursorOrder[0]
		s.cursorOrder = s.cursorOrder[1:]
		delete(s.cursorCache, evict)
	}
	s.cursorCache[hash] = img
	s.cursorOrder = append(s.cursorOrder, hash)
}

func (s *Session) getCursorCache(hash string) (cachedCursorImg, bool) {
	if hash == "" {
		return cachedCursorImg{}, false
	}
	s.cursorCacheMu.Lock()
	defer s.cursorCacheMu.Unlock()
	img, ok := s.cursorCache[hash]
	if ok {
		for i, k := range s.cursorOrder {
			if k == hash {
				s.cursorOrder = append(append(s.cursorOrder[:i], s.cursorOrder[i+1:]...), hash)
				break
			}
		}
	}
	return img, ok
}
