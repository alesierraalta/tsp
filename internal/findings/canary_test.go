package findings

import "testing"

func TestCanaryBrokenOnPurpose(t *testing.T) { t.Fatal("broken on purpose: CI must be red") }
