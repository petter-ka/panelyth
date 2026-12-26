package media

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		kind Kind
		ext  string
		ok   bool
	}{
		{"IMG_0001.JPG", KindImage, "jpg", true},
		{"a.b.c.tiff", KindImage, "tiff", true},
		{"clip.MP4", KindVideo, "mp4", true},
		{"movie.webm", KindVideo, "webm", true},
		{"old.AVI", KindVideo, "avi", true},
		{"old.wmv", KindVideo, "wmv", true},
		{"photo.HEIC", KindImage, "heic", true},
		{"a.avif", KindImage, "avif", true},
		{"DSC1.ARW", KindImage, "arw", true},
		{"tape.mpg", KindVideo, "mpg", true},
		{"notes.txt", 0, "txt", false},
		{".jpg", 0, "", false},      // dot-file with no stem
		{"noext", 0, "", false},     // no extension
		{"trailing.", 0, "", false}, // empty extension
	}
	for _, c := range cases {
		kind, ext, ok := Classify(c.name)
		if ok != c.ok || ext != c.ext || (ok && kind != c.kind) {
			t.Errorf("%s: got (%v,%q,%v)", c.name, kind, ext, ok)
		}
	}
}

func TestClassifyFileTellsRecordingsFromTypeScript(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		name string
		size int64
		want bool
	}{
		{"00001.MTS", mb / 192 * 192, true}, {"tv.ts", mb / 188 * 188, true},
		{"index.ts", 188 * 20, false}, {"server.mts", 4_321, false}, {"generated.ts", mb + 1, false},
		{"a.txt", mb / 188 * 188, false}, {"clip.mp4", 1, true},
	} {
		if kind, _, ok := ClassifyFile(c.name, c.size); ok != c.want || (ok && kind != KindVideo) {
			t.Errorf("%s with %d bytes: %v %v", c.name, c.size, kind, ok)
		}
	}
	if _, _, ok := Classify("index.ts"); ok {
		t.Error("the name alone must not make a .ts file a video")
	}
}

func TestKindRoundTrip(t *testing.T) {
	for _, k := range []Kind{KindDir, KindImage, KindVideo} {
		if got, ok := ParseKind(k.String()); !ok || got != k {
			t.Fatalf("%v", k)
		}
	}
	if _, ok := ParseKind("nope"); ok {
		t.Fatal("parsed unknown kind")
	}
}
