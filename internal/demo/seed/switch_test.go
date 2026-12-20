package seed

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestSwitchableUsers(t *testing.T) {
	result := SwitchableUsers()
	assert.Len(t, result, 2)

	var keys []string
	for _, user := range result {
		keys = append(keys, user.Key)
	}
	expectedKeys := []string{"demo-dev", "demo-manager"}
	assert.ElementsMatch(t, expectedKeys, keys)
}

func TestIsSwitchableUser(t *testing.T) {

	devID := UserID("demo-dev")
	managerID := UserID("demo-manager")
	qaID := UserID("demo-qa")
	randomID := uuid.New()
	emptyID := uuid.Nil

	assert.True(t, IsSwitchableUser(devID))
	assert.True(t, IsSwitchableUser(managerID))
	assert.False(t, IsSwitchableUser(qaID))
	assert.False(t, IsSwitchableUser(randomID))
	assert.False(t, IsSwitchableUser(emptyID))
}
