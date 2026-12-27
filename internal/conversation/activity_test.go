package conversation

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/knadh/go-i18n"
)

func TestMessageActivityContent(t *testing.T) {
	turkish, err := i18n.NewFromFile("../../i18n/tr-TR.json")
	if err != nil {
		t.Fatal(err)
	}
	en, tr := &Manager{i18n: testutil.NewI18n(t)}, &Manager{i18n: turkish}

	for _, tc := range []struct{ activity, value, en, tr string }{
		{models.ActivityAssignedUserChange, "Ayşe", "Assigned to Ayşe by Ali", "Ali, görüşmeyi Ayşe adlı temsilciye atadı"},
		{models.ActivityAssignedTeamChange, "Sales", "Assigned to Sales team by Ali", "Ali, görüşmeyi Sales ekibine atadı"},
		{models.ActivityAssigneeUserRemoved, "Ayşe", "Ali removed Ayşe as assignee", "Ali, Ayşe adlı temsilcinin atamasını kaldırdı"},
		{models.ActivitySelfAssign, "Ali", "Ali self-assigned this conversation", "Ali görüşmeyi üstlendi"},
		{models.ActivitySelfUnassign, "Ali", "Ali unassigned themselves", "Ali görüşmeyi bıraktı"},
		{models.ActivityPriorityChange, "High", "Ali set priority to High", "Ali, önceliği Yüksek olarak ayarladı"},
		{models.ActivityStatusChange, "Resolved", "Ali marked the conversation as Resolved", "Ali, görüşmenin durumunu Çözüldü yaptı"},
		{models.ActivityStatusChange, "Waiting on hotel", "Ali marked the conversation as Waiting on hotel", "Ali, görüşmenin durumunu Waiting on hotel yaptı"},
		{models.ActivityTagAdded, "{actor}", "Ali added tag {actor}", "Ali, {actor} etiketini ekledi"},
		{models.ActivityTagRemoved, "vip", "Ali removed tag vip", "Ali, vip etiketini kaldırdı"},
		{models.ActivitySLASet, "Gold", "Ali set Gold SLA policy", "Ali, Gold SLA politikasını uyguladı"},
		{models.ActivityParticipantAdded, "Can", "Can joined the conversation", "Can görüşmeye katıldı"},
	} {
		for m, want := range map[*Manager]string{en: tc.en, tr: tc.tr} {
			if got, err := m.getMessageActivityContent(tc.activity, tc.value, "Ali "); err != nil || got != want {
				t.Errorf("%s: got %q, %v, want %q", tc.activity, got, err, want)
			}
		}
	}
}
