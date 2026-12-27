package tikfinity

import "testing"

func TestParseChat(t *testing.T) {
	r, err := Parse([]byte(`{"event":"chat","data":{"uniqueId":"alice","nickname":"Alice ✨","comment":"  !play ","msgId":7301234567890123456}}`))
	if err != nil || r.Event == nil {
		t.Fatalf("parse: %v %+v", err, r)
	}
	e := r.Event
	if e.Type != TypeComment || e.UserID != "alice" || e.Name != "alice" || e.Comment != "!play" || e.ID != "chat:7301234567890123456" {
		t.Fatalf("bad event %+v", e)
	}
}

func TestParseTypes(t *testing.T) {
	cases := map[string]string{
		`{"event":"like","data":{"uniqueId":"a","likeCount":"15","msgId":"1"}}`:  TypeLike,
		`{"event":"share","data":{"uniqueId":"a","msgId":"2"}}`:                  TypeShare,
		`{"event":"follow","data":{"uniqueId":"a","msgId":"3"}}`:                 TypeFollow,
		`{"event":"member","data":{"uniqueId":"a","msgId":"4"}}`:                 TypeJoin,
		`{"event":"gift","data":{"uniqueId":"a","giftType":2,"diamondCount":5}}`: TypeGift,
	}
	for raw, want := range cases {
		r, err := Parse([]byte(raw))
		if err != nil || r.Event == nil || r.Event.Type != want {
			t.Errorf("%s → %+v %v, want %s", raw, r, err, want)
		}
	}
	r, _ := Parse([]byte(`{"event":"like","data":{"uniqueId":"a","likeCount":15}}`))
	if r.Event.Likes != 15 {
		t.Errorf("likes = %d", r.Event.Likes)
	}
}

func TestParseRoomAndIgnored(t *testing.T) {
	for raw, want := range map[string]string{
		`{"event":"roomUser","data":{"viewerCount":12}}`: RoomLive,
		`{"event":"streamEnd","data":{}}`:                RoomEnded,
		`{"event":"disconnected","data":{}}`:             RoomUnknown,
	} {
		r, _ := Parse([]byte(raw))
		if r.Room != want {
			t.Errorf("%s room=%q want %q", raw, r.Room, want)
		}
	}
	r, _ := Parse([]byte(`{"event":"emote","data":{"uniqueId":"a"}}`))
	if r.Event != nil || r.Ignored == "" {
		t.Errorf("emote should be ignored: %+v", r)
	}
	r, _ = Parse([]byte(`{"event":"chat","data":{"comment":"hi"}}`))
	if r.Event != nil {
		t.Errorf("no user should be ignored")
	}
	if _, err := Parse([]byte(`not json`)); err == nil {
		t.Errorf("want error for bad json")
	}
}

func TestGiftStreak(t *testing.T) {
	d := NewDedup(16)
	counted := 0
	total := 0
	// Streakable gift (giftType 1): 5 frames, only repeatEnd counts; the
	// final frame is delivered twice (re-delivery) and must count once.
	frames := []string{
		`{"event":"gift","data":{"uniqueId":"bob","giftId":5655,"giftType":1,"diamondCount":1,"repeatCount":1,"repeatEnd":false,"groupId":"g1","msgId":"m1"}}`,
		`{"event":"gift","data":{"uniqueId":"bob","giftId":5655,"giftType":1,"diamondCount":1,"repeatCount":2,"repeatEnd":false,"groupId":"g1","msgId":"m2"}}`,
		`{"event":"gift","data":{"uniqueId":"bob","giftId":5655,"giftType":1,"diamondCount":1,"repeatCount":5,"repeatEnd":true,"groupId":"g1","msgId":"m5"}}`,
		`{"event":"gift","data":{"uniqueId":"bob","giftId":5655,"giftType":1,"diamondCount":1,"repeatCount":5,"repeatEnd":1,"groupId":"g1","msgId":"m6"}}`,
	}
	pending := 0
	for _, f := range frames {
		r, err := Parse([]byte(f))
		if err != nil {
			t.Fatal(err)
		}
		if r.Pending {
			pending++
			continue
		}
		if r.Event == nil || d.Seen(r.Event.ID) {
			continue
		}
		counted++
		total += r.Event.Diamonds
	}
	if pending != 2 || counted != 1 || total != 5 {
		t.Fatalf("pending=%d counted=%d diamonds=%d; want 2,1,5", pending, counted, total)
	}
	// Non-streak gift (giftType != 1) counts without repeatEnd; dedup by msgId.
	g := `{"event":"gift","data":{"uniqueId":"carol","giftType":2,"diamondCount":99,"repeatCount":1,"msgId":"x9"}}`
	r1, _ := Parse([]byte(g))
	r2, _ := Parse([]byte(g))
	if r1.Event == nil || d.Seen(r1.Event.ID) || !d.Seen(r2.Event.ID) || r1.Event.Diamonds != 99 {
		t.Fatalf("non-streak gift dedup failed: %+v", r1.Event)
	}
}

func TestDedupRing(t *testing.T) {
	d := NewDedup(2)
	if d.Seen("a") || d.Seen("b") || !d.Seen("a") {
		t.Fatal("basic dedup")
	}
	d.Seen("c") // evicts a
	if d.Seen("a") {
		t.Fatal("a should have been evicted")
	}
}

func TestSyntheticIDStable(t *testing.T) {
	raw := `{"event":"like","data":{"uniqueId":"a","likeCount":3,"createTime":"1700"}}`
	r1, _ := Parse([]byte(raw))
	r2, _ := Parse([]byte(raw))
	if r1.Event.ID != r2.Event.ID {
		t.Fatal("same frame must give the same id")
	}
	r3, _ := Parse([]byte(`{"event":"like","data":{"uniqueId":"a","likeCount":3,"createTime":"1701"}}`))
	if r3.Event.ID == r1.Event.ID {
		t.Fatal("different frames must differ")
	}
}
