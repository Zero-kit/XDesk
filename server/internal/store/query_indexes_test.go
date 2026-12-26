package store

import (
	"strings"
	"testing"
)

func TestOwnerListQueriesSeekWithoutSort(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct{ query, index string }{
		{listDevicesSQL, "idx_devices_owner_group"},
		{listSessionsSQL, "idx_sessions_owner_seen"},
	} {
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+tc.query, "owner")
		if err != nil {
			t.Fatal(err)
		}
		var plan string
		for rows.Next() {
			var a, b, c int
			var detail string
			if err := rows.Scan(&a, &b, &c, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail + "\n"
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(plan, "SEARCH") || !strings.Contains(plan, tc.index) || strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("unexpected plan for %s: %s", tc.index, plan)
		}
	}
}

func TestUpdatePoliciesUseOneLatestTaskPerDevice(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.db.Exec(`
		INSERT INTO users (id, username, password_hash, created_at) VALUES ('u','u','',0);
		INSERT INTO sessions (id,user_id,token_hash,created_at,last_seen_at) VALUES ('s','u','',0,0);
		INSERT INTO devices (id,user_id,name,last_seen_at) VALUES ('a','u','a',0), ('b','u','b',0);
		INSERT INTO device_update_tasks (user_id,device_id,policy_rev,channel,target_version,asset_name,asset_url,asset_sha256,status,created_at,updated_at)
		VALUES ('u','a',0,'stable','1','','','','failed',5,5),
		       ('u','a',0,'stable','2','','','','pending',5,5),
		       ('u','a',0,'stable','0','','','','canceled',4,4)`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetUpdatePolicies("u", "s")
	if err != nil || len(got.Devices) != 2 || got.Devices[0].TaskStatus != "pending" || got.Devices[0].TaskVersion != "2" ||
		got.Devices[1].TaskStatus != "" || got.Devices[1].TaskVersion != "" {
		t.Fatalf("unexpected policies: %+v, %v", got, err)
	}
}

func TestPruneAuditLimitWithGaps(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.db.Exec(`
		INSERT INTO users (id, username, password_hash, created_at) VALUES ('u','u','',0);
		INSERT INTO audit_logs (id,user_id,action,created_at) VALUES (1,'u','a',90),(8,'u','b',2),(14,'u','c',1)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{1, 0} {
		if got, err := s.PruneAuditLogs(0, 2); err != nil || got != want {
			t.Fatalf("pruned %d, want %d: %v", got, want, err)
		}
	}
	if logs, err := s.ListAuditLogs("u", 10); err != nil || len(logs) != 2 || logs[0].ID != 8 || logs[1].ID != 14 {
		t.Fatalf("unexpected retained logs: %+v, %v", logs, err)
	}
}

func BenchmarkListDevicesByOwner(b *testing.B) {
	for _, name := range []string{"scan", "indexed"} {
		b.Run(name, func(b *testing.B) {
			s, err := Open(":memory:")
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			if name == "scan" {
				if _, err := s.db.Exec("DROP INDEX idx_devices_owner_group"); err != nil {
					b.Fatal(err)
				}
			}
			// Ten devices requested out of 2,010 in a private memory database.
			_, err = s.db.Exec(`
				INSERT INTO users (id,username,password_hash,created_at) VALUES ('u','u','',0),('v','v','',0);
				WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<2010)
				INSERT INTO devices (id,user_id,name,last_seen_at)
				SELECT n, CASE WHEN n<=10 THEN 'u' ELSE 'v' END, n, 0 FROM seq`)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				list, err := s.ListDevices("u")
				if err != nil || len(list) != 10 {
					b.Fatalf("devices=%d err=%v", len(list), err)
				}
			}
		})
	}
}
