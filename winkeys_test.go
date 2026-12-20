package terminal

import (
	"testing"
	"unicode/utf16"
	"unsafe"
)

// winPress is the key press a console makes for one UTF-16 unit of a sequence
func winPress(u uint16) winRecord {
	return winRecord{kind: winKeyEvent, down: 1, repeat: 1, char: u}
}

// A press types its character, the units of a pair joined; Alt's release types
// what the number pad composed; a press with no character and no scan code is
// the console's NUL. A release, a modifier, a key with no sequence and a record
// that is no key type nothing, and a size record is reported
func TestConsoleRecordsTypeTheirCharacters(t *testing.T) {
	if n := unsafe.Sizeof(winRecord{}); n != 20 {
		t.Fatalf("a record is %d bytes, the system's INPUT_RECORD 20", n)
	}
	key := func(down uint32, vk, scan, char uint16, state uint32) winRecord {
		return winRecord{kind: winKeyEvent, down: down, repeat: 1, vk: vk, scan: scan, char: char, state: state}
	}
	repeated := func(n, char uint16) winRecord {
		r := winPress(char)
		r.repeat = n
		return r
	}
	for _, c := range []struct {
		name  string
		recs  []winRecord
		want  string
		sized bool
	}{
		{name: "a sequence, a press a unit", recs: []winRecord{winPress(0x1b), winPress('['), winPress('A')}, want: "\x1b[A"},
		{name: "a key's press and release", recs: []winRecord{key(1, 'A', 0x1e, 'a', 0), key(0, 'A', 0x1e, 'a', 0)}, want: "a"},
		{name: "past ASCII", recs: []winRecord{winPress(0xe9), winPress(0x20ac)}, want: "é€"},
		{name: "a pair, a release between its halves", recs: []winRecord{winPress(0xd83d), key(0, 0, 0, 0xd83d, 0), winPress(0xde00)}, want: "😀"},
		{name: "a high half alone", recs: []winRecord{winPress(0xd83d), winPress('a')}, want: "\ufffda"},
		{name: "a low half alone", recs: []winRecord{winPress(0xde00)}, want: "\ufffd"},
		{name: "a key held", recs: []winRecord{repeated(3, 'y')}, want: "yyy"},
		{name: "a repeat count of none", recs: []winRecord{repeated(0, 'z')}, want: "z"},
		{name: "Alt's release after the number pad", recs: []winRecord{key(1, winVKMenu, 0x38, 0, 2), key(1, 0x64, 0x4b, 0, 2), key(0, winVKMenu, 0x38, 0xe9, 0)}, want: "é"},
		{name: "Alt's release alone", recs: []winRecord{key(1, winVKMenu, 0x38, 0, 2), key(0, winVKMenu, 0x38, 0, 0)}},
		{name: "the console's NUL", recs: []winRecord{key(1, '2', 0, 0, 0x18)}, want: "\x00"},
		{name: "Shift alone", recs: []winRecord{key(1, 0x10, 0x2a, 0, 0x10), key(0, 0x10, 0x2a, 0, 0)}},
		{name: "Shift played with no scan code", recs: []winRecord{key(1, 0x10, 0, 0, 0x10)}},
		{name: "a key with no sequence", recs: []winRecord{key(1, '1', 0x02, 0, 8), key(1, 0x5d, 0x5d, 0, 0)}},
		{name: "focus, a menu and the mouse", recs: []winRecord{{kind: 0x10, down: 1}, {kind: 0x8}, {kind: 0x2, char: 'x'}}},
		{name: "a resize between keys", recs: []winRecord{winPress('a'), {kind: winSizeEvent, down: 100 | 30<<16}, winPress('b')}, want: "ab", sized: true},
	} {
		var k winKeys
		out, done, sized := k.take(make([]byte, 0, 64), c.recs)
		if string(out) != c.want || done != len(c.recs) || sized != c.sized {
			t.Errorf("%s: typed %q, %d of %d records, sized %v", c.name, out, done, len(c.recs), sized)
		}
	}
}

// winFuzzRecords makes records of data, three bytes each, in forms known to
// type or not, and returns them with the UTF-16 units they type
func winFuzzRecords(data []byte) (recs []winRecord, units []uint16, sized bool) {
	for ; len(data) >= 3; data = data[3:] {
		u := uint16(data[1])<<8 | uint16(data[2])
		if data[0]&0x80 != 0 {
			u = 0xd800 | u&0x7ff // half the units are surrogates
		}
		switch form := data[0] & 0x0f; form {
		case 0, 1, 2, 3:
			n := uint16(form)
			r := winPress(u)
			r.repeat, r.char = n, max(u, 1)
			recs = append(recs, r)
			for range max(n, 1) {
				units = append(units, r.char)
			}
		case 4:
			recs = append(recs, winRecord{kind: winKeyEvent, vk: winVKMenu, repeat: 1, char: max(u, 1)})
			units = append(units, max(u, 1))
		case 5:
			recs = append(recs, winRecord{kind: winKeyEvent, down: 1, repeat: 1, vk: '2', state: 0x18})
			units = append(units, 0)
		case 6:
			recs = append(recs, winRecord{kind: winKeyEvent, repeat: 1, vk: 'A', scan: 0x1e, char: u})
		case 7:
			recs = append(recs, winRecord{kind: winKeyEvent, down: 1, repeat: 1, vk: 0x10 + uint16(data[1]%3), scan: uint16(data[2])})
		case 8:
			recs = append(recs, winRecord{kind: winKeyEvent, down: 1, repeat: 1, vk: 0x26, scan: 0x48})
		case 9:
			recs, sized = append(recs, winRecord{kind: winSizeEvent, down: uint32(u)}), true
		default:
			recs = append(recs, winRecord{kind: uint16(form), down: uint32(u), char: u})
		}
	}
	return recs, units, sized
}

// However reads split the records, and however little room a read has, the
// bytes are the UTF-8 of the units typed: a pair whose halves two reads took
// comes out whole, a repeat that outruns a read goes on in the next, and
// records that type nothing give no bytes
func FuzzConsoleRecordsTypeTheSameHoweverReadsSplitThem(f *testing.F) {
	f.Add([]byte("\x00\x00a\x80\x00\x3d\x80\x06\x00\x03\x00y"), uint64(0b101), uint8(0))
	f.Add([]byte("\x80\x00\x3d\x06\x00a\x09\x00\x00\x80\x06\x00\x05\x00\x00"), uint64(1), uint8(7))
	f.Add([]byte("\x83\x01\x00\x07\x00\x2a\x04\x00\xe9\x0a\x00\x00"), uint64(0), uint8(250))
	f.Fuzz(func(t *testing.T, data []byte, split uint64, room uint8) {
		recs, units, wantSized := winFuzzRecords(data)
		want := string(utf16.Decode(units))

		var k winKeys
		var got []byte
		gotSized := false
		buf := make([]byte, 0, winUnitRoom+int(room))
		for len(recs) > 0 {
			// a read takes one record more for each zero bit of split
			n := 1
			for ; n < len(recs) && split&1 == 0; n++ {
				split >>= 1
			}
			split >>= 1
			for read := recs[:n]; len(read) > 0; {
				out, done, sized := k.take(buf, read)
				if len(out) == 0 && done < len(read) {
					t.Fatalf("a read with %d bytes of room typed nothing and left records", cap(buf))
				}
				got, gotSized, read = append(got, out...), gotSized || sized, read[done:]
			}
			recs = recs[n:]
		}
		// a high half the records ended on is still waiting for its other
		if k.high != 0 {
			got = append(got, "\ufffd"...)
		}
		if string(got) != want || gotSized != wantSized {
			t.Fatalf("typed %q, sized %v; the units are %q, sized %v", got, gotSized, want, wantSized)
		}
	})
}
