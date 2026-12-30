package main

import "testing"

func TestEmptyMatch(t *testing.T) {
	r := Record{Covered: modes, Sets: []Set{}}
	if len(missing(r, modes, 0, sourceOfficial)) > 0 {
		t.Fatal("repeat negative result")
	}
	if aliases(nil).matchInfo(Song{Title: "Hello", Artists: []string{"Artist"}}, Set{Titles: []string{"Hello World"}, Artists: []string{"Other"}}).Similarity != 0 {
		t.Fatal("wrong artist")
	}
}

func TestMatchInfo(t *testing.T) {
	song := Song{Title: "Hello", Artists: []string{"Artist"}}
	for title, want := range map[string]float64{"ＨＥＬＬＯ": 1, "Hello (TV)": .91, "Hello World": 0} {
		c := aliases(nil).matchInfo(song, Set{Titles: []string{"Hello World", title}, Artists: []string{"Artist feat. Guest"}})
		if c.Similarity != want {
			t.Errorf("%s: %+v", title, c)
		}
	}
}

func TestSongIdentity(t *testing.T) {
	names := aliases{}
	names.learn([]Set{{Artists: []string{"Camellia", "かめりあ"}}})
	for _, tt := range []struct {
		title, artist, mapTitle, mapArtist string
		want                               bool
	}{
		{"Nobody", "Feryquitous", "Nobody", "OneRepublic", false},
		{"With You", "AIKA", "With You", "Aika", true},
		{"Dedication", "void (Mournfinale)", "Dedication", "void", true},
		{"Σtealth-Δash", "かめりあ", "Σtealth-Δash", "Camellia", true},
		{"frozen", "Wisp X", "Frozen Leaves", "Wisp X", false},
		{"°F", "DJ Raisei", "F", "DJ Raisei", false},
		{"Nobody", "An", "Nobody", "Hanatan", false},
		{"Nobody", "Artist", "Nobody (Remix)", "Artist", false},
	} {
		s := Song{Title: tt.title, Artists: []string{tt.artist}}
		b := Set{Titles: []string{tt.mapTitle}, Artists: []string{tt.mapArtist}}
		if (names.matchInfo(s, b).Similarity > 0) != tt.want {
			t.Error(tt)
		}
	}
}
