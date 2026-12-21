package store

import "testing"

func TestAuditPageStable(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"a", "b"} {
		if err := s.CreateUser(User{ID: id, Username: id, PasswordHash: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(user string, ts int64) {
		if err := s.AddAuditLog(AuditLog{UserID: user, CreatedAt: ts, Action: "session.tool"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 103; i++ {
		insert("a", 50)
	}
	insert("b", 49)
	page, err := s.AuditPage("a", 100, 0, 0)
	if err != nil || len(page) != 100 {
		t.Fatal(err, len(page))
	}
	insert("a", 51)
	next, err := s.AuditPage("a", 100, page[99].CreatedAt, page[99].ID)
	if err != nil || len(next) != 3 || next[0].ID != 3 || next[2].ID != 1 {
		t.Fatal(err, next)
	}
}
