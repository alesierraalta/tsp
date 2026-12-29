package findings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/state"
)

type otherRegistryDoc struct {
	Version int    `json:"version"`
	Branch  string `json:"branch"`
	Loop    *Loop  `json:"loop"`
}

func loadOtherBranchCoverage(top, currentBranch string, runGit covGitFunc) map[string]map[string]bool {
	common, err := runGit(top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil
	}
	root, err := state.Root()
	if err != nil {
		return nil
	}
	dir := findingsRegistryDir(root, strings.TrimSpace(common))
	return readOtherBranchCoverageDir(dir, currentBranch)
}

func readOtherBranchCoverageDir(dir, currentBranch string) map[string]map[string]bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	set := map[string]map[string]bool{}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		addOtherBranchCoverageFile(filepath.Join(dir, ent.Name()), currentBranch, set)
	}
	return set
}

func otherBranchRegistryUsable(doc *otherRegistryDoc, currentBranch string) bool {
	return doc.Version >= 1 && doc.Version <= 2 && doc.Branch != "" && doc.Branch != currentBranch && doc.Loop != nil
}

func addOtherBranchCoverageFile(path, currentBranch string, set map[string]map[string]bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc otherRegistryDoc
	if json.Unmarshal(b, &doc) != nil || !otherBranchRegistryUsable(&doc, currentBranch) {
		return
	}
	for _, round := range doc.Loop.Rounds {
		if round.RanNoTest {
			continue
		}
		addRoundCoverageEntries(round.Coverage, set)
	}
}

func addRoundCoverageEntries(cov *CoverageRecord, set map[string]map[string]bool) {
	if cov == nil || cov.Scoped {
		return
	}
	for path, e := range cov.Entries {
		if set[path] == nil {
			set[path] = map[string]bool{}
		}
		set[path][e.HeadMode+"\x00"+e.HeadOID] = true
	}
}

func filterCrossBranchCovered(top, currentBranch, commitRef string, curDiff map[string]CoverageEntry, paths []string, runGit covGitFunc) []string {
	if len(paths) == 0 {
		return paths
	}
	other := loadOtherBranchCoverage(top, currentBranch, runGit)
	if len(other) == 0 {
		return paths
	}
	trees := treeCache{}
	var treeFailed bool
	var remaining []string
	for _, path := range paths {
		mode, oid := "", ""
		if e, ok := curDiff[path]; ok {
			mode, oid = e.HeadMode, e.HeadOID
		} else if treeFailed {
			remaining = append(remaining, path)
			continue
		} else {
			m, o, err := trees.lookup(top, commitRef, path, runGit)
			if err != nil {
				treeFailed = true
				remaining = append(remaining, path)
				continue
			}
			mode, oid = m, o
		}
		if other[path][mode+"\x00"+oid] {
			continue
		}
		remaining = append(remaining, path)
	}
	return remaining
}
