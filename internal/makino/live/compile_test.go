package live

import (
	"testing"

	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/proto/pmaster"
)

func TestCompileRuiLevelSixVocalUpScore(t *testing.T) {
	const skillID = "sk-rui-02-eve-01-2"
	for _, spelling := range []string{"vocal-up", "vocal_up"} {
		t.Run(spelling, func(t *testing.T) {
			id := "ef-score_get_by_status_effect_type_grade-" + spelling + "-3900-chart_dependence"
			in := &Input{
				Skills: map[string]*pmaster.Skill{skillID: {
					Id: skillID, CategoryType: penum.SkillCategoryType_SkillCategoryType_Active,
					Levels: []*pmaster.SkillLevel{{
						Level: 6, Stamina: 149, CoolTime: 30, ProbabilityPermil: 1000,
						SkillDetails: []*pmaster.SkillDetail{{EfficacyId: id}},
					}},
				}},
				Efficacies: map[string]*pmaster.SkillEfficacy{id: {Id: id, Type: penum.SkillEfficacyType_SkillEfficacyType_ScoreGetByStatusEffectTypeGrade}},
			}
			skill, err := compileSkill(in, &papi.LiveDeckCardSkill{Index: 2, SkillId: skillID, SkillLevel: 6})
			if err != nil {
				t.Fatal(err)
			}
			effect := skill.effects[0]
			if effect.id != id || effect.value != 3900 || effect.secondary != penum.StatusEffectType_StatusEffectType_VocalUp {
				t.Fatalf("got ID %q, power %d, status %v", effect.id, effect.value, effect.secondary)
			}
		})
	}
}
