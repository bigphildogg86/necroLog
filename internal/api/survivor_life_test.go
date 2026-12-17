package api

import (
	"context"
	"testing"
)

func TestCharacterLifeKeepsSkillsAndLearningWithTheRightLife(t *testing.T) {
	db := harnessDB(t)
	for _, stmt := range []string{
		`INSERT INTO players(id,display_name,first_seen_at,last_seen_at) VALUES ('sam','Sam',1,35000)`,
		`INSERT INTO deaths(player_id,died_at,hours_alive,zombie_kills) VALUES ('sam',20000,4,5)`,
		`INSERT INTO events(ts,kind,actor,payload,source,source_ref) VALUES
			(1000,'character.created','sam','{}','logs','created-a'),
			(4000,'skill.snapshot','sam','{"skills":{"Carpentry":8,"Cooking":2}}','logs','skills-a'),
			(8000,'player.book_pages','sam','{"book_type":"Base.BookCarpentry1","title":"Carpentry I","before":0,"page":40,"length":220}','logs','book-a'),
			(19000,'player.tv_exposure','sam','{"game_seconds":60,"elapsed_ms":5000}','logs','tv-a'),
			(20000,'skill.snapshot','sam','{"skills":{"Carpentry":9}}','logs','last-skill-a'),
			(21000,'skill.snapshot','sam','{"skills":{"Carpentry":9,"Cooking":2}}','logs','old-skill'),
			(23000,'character.created','sam','{}','logs','created-b'),
			(26000,'skill.snapshot','sam','{"skills":{"Cooking":1}}','logs','skills-b'),
			(28000,'player.book_pages','sam','{"book_type":"Base.BookCooking1","title":"Cooking I","before":0,"page":11,"length":220}','logs','book-b')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	handler := NewDashboardHandler(db, "default")
	old, err := handler.characterLife(ctx, "default", "sam", 20000, false)
	if err != nil || len(old.Skills) != 1 || old.Skills[0] != (lifeSkill{"Carpentry", 9}) ||
		old.Learning == nil || old.Learning.Activity.Pages != 40 || old.Learning.Activity.TVSeconds != 60 ||
		len(old.Learning.Books) != 1 || old.Learning.Books[0].Title != "Carpentry I" {
		t.Fatalf("completed life = %+v, err = %v", old, err)
	}
	current, err := handler.characterLife(ctx, "default", "sam", currentLifeEnd, true)
	if err != nil || len(current.Skills) != 1 || current.Skills[0] != (lifeSkill{"Cooking", 1}) ||
		current.Learning == nil || current.Learning.Activity.Pages != 11 || current.Learning.Activity.TVSeconds != 0 ||
		len(current.Learning.Books) != 1 || current.Learning.Books[0].Title != "Cooking I" {
		t.Fatalf("current life = %+v, err = %v", current, err)
	}
}
