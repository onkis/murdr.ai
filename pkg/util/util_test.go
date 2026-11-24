package util

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestParseBool(t *testing.T) {
	tests := []struct {
		input    interface{}
		expected bool
	}{
		{"true", true},        // valid true
		{"false", false},      // valid false
		{1, true},             // 1 should parse to true
		{0, false},            // 0 should parse to false
		{nil, false},          // nil should parse to false
		{"not_a_bool", false}, // invalid string
		{"TRUE", true},        // capital 'TRUE' should parse to true
		{"False", false},      // capital 'False' should parse to false
		{"", false},           // empty string should parse to false
	}

	for _, test := range tests {
		result := ParseBool(test.input)
		assert.Equal(t, test.expected, result)
	}
}

func TestRandomString(t *testing.T) {

	var randOne string = RandomString(12)
	var randTwo string = RandomString(12)

	t.Logf("Random String One %v", randOne)
	t.Logf("Random String Two %v", randTwo)

	if randOne == randTwo {
		t.Errorf("RandomString produced two of the same strings %v == %v", randOne, randTwo)
	}
}

func TestRandomDuration(t *testing.T) {
	var inputMin time.Duration = 10
	var inputMax time.Duration = 20

	// Verify it returns a random time.Duration that's between min and max
	result := RandomDuration(inputMin, inputMax)
	assert.LessOrEqual(t, result, inputMax, "gave number greater than max")
	assert.GreaterOrEqual(t, result, inputMin, "gave number less than min")

	// Verify it returns min if max is less than min
	inputMax = 5
	result = RandomDuration(inputMin, inputMax)
	assert.Equal(t, inputMin, result, "expected to return min when max was less than min")
}

func TestPublicHost(t *testing.T) {
	t.Setenv("HOST", "  https://bot.example.com/// ")
	assert.Equal(t, "https://bot.example.com", PublicHost())

	t.Setenv("HOST", "")
	assert.Equal(t, "", PublicHost())
}

func TestLoadEnvByPathToleratesMissingFile(t *testing.T) {
	t.Setenv("LOAD_ENV_PROBE", "from-process")
	LoadEnvByPath(t.TempDir() + "/missing.env")
	assert.Equal(t, "from-process", os.Getenv("LOAD_ENV_PROBE"))
}
