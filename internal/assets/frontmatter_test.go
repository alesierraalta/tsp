package assets

import (
	"io/fs"
	"testing"
)

func TestFrontmatterAuthorReadsTheShapesAHandlerWrites(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "metadata author, double quoted",
			body: "---\nname: alpha\nmetadata:\n  author: \"jane-user\"\n  version: \"1.0\"\n---\n\n# Alpha\n",
			want: "jane-user",
		},
		{
			name: "metadata author, single quoted",
			body: "---\nname: alpha\nmetadata:\n  author: 'jane-user'\n---\n",
			want: "jane-user",
		},
		{
			name: "metadata author, bare",
			body: "---\nname: alpha\nmetadata:\n  author: jane-user\n---\n",
			want: "jane-user",
		},
		{
			name: "top-level author",
			body: "---\nname: alpha\nauthor: jane-user\n---\n",
			want: "jane-user",
		},
		{
			name: "metadata author wins over top-level",
			body: "---\nauthor: top-user\nmetadata:\n  author: nested-user\n---\n",
			want: "nested-user",
		},
		{
			name: "utf-8 bom",
			body: "\ufeff---\nname: alpha\nmetadata:\n  author: jane-user\n---\n",
			want: "jane-user",
		},
		{
			name: "leading blank lines",
			body: "\n\n---\nname: alpha\nmetadata:\n  author: jane-user\n---\n",
			want: "jane-user",
		},
		{
			name: "delimiter with trailing spaces",
			body: "---   \nname: alpha\nmetadata:\n  author: jane-user\n---  \n",
			want: "jane-user",
		},
		{
			name: "crlf line endings",
			body: "---\r\nname: alpha\r\nmetadata:\r\n  author: jane-user\r\n---\r\n",
			want: "jane-user",
		},
		{
			name: "inline comment stripped",
			body: "---\nname: alpha\nmetadata:\n  author: jane-user # renamed by hand\n---\n",
			want: "jane-user",
		},
		{
			name: "hash inside quotes is not a comment",
			body: "---\nname: alpha\nmetadata:\n  author: \"jane # user\"\n---\n",
			want: "jane # user",
		},
		{
			name: "metadata header with an inline comment",
			body: "---\nname: alpha\nmetadata: # identity\n  author: jane-user\n---\n",
			want: "jane-user",
		},
		{
			name: "folded scalar is unknown",
			body: "---\nname: alpha\nmetadata:\n  author: >\n    jane-user\n---\n",
			want: "",
		},
		{
			name: "literal scalar is unknown",
			body: "---\nname: alpha\nmetadata:\n  author: |\n    jane-user\n---\n",
			want: "",
		},
		{
			name: "no frontmatter",
			body: "# Alpha\nmetadata:\n  author: jane-user\n",
			want: "",
		},
		{
			name: "no author",
			body: "---\nname: alpha\n---\n",
			want: "",
		},
		{
			name: "comment only author",
			body: "---\nname: alpha\nmetadata:\n  author: # nobody\n---\n",
			want: "",
		},
		{
			name: "unterminated quote is unknown",
			body: "---\nname: alpha\nmetadata:\n  author: \"jane-user\n---\n",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FrontmatterAuthor([]byte(tc.body)); got != tc.want {
				t.Fatalf("FrontmatterAuthor() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestForeignSkillAuthorComparesTrimmedAndCaseInsensitively(t *testing.T) {
	sameAuthor := []byte("---\nname: go-testing\nmetadata:\n  author: \" ALESIERRAALTA \"\n---\n")
	if author, foreign := ForeignSkillAuthor("go-testing", sameAuthor); foreign {
		t.Fatalf("same author reported foreign (%q)", author)
	}

	other := []byte("---\nname: go-testing\nmetadata:\n  author: \"Gentleman-Programming\" # another tool\n---\n")
	author, foreign := ForeignSkillAuthor("go-testing", other)
	if !foreign || author != "Gentleman-Programming" {
		t.Fatalf("ForeignSkillAuthor() = (%q, %v), want the other author and true", author, foreign)
	}

	block := []byte("---\nname: go-testing\nmetadata:\n  author: >\n    gentleman-programming\n---\n")
	if author, foreign := ForeignSkillAuthor("go-testing", block); foreign {
		t.Fatalf("a block scalar must read as unknown, got foreign (%q)", author)
	}
}

func TestForeignAuthorRecognisesAnAuthorThisBuildDoesNotShip(t *testing.T) {
	shipped, err := fs.ReadFile(Skills(), "go-testing/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if author := FrontmatterAuthor(shipped); author == "" || ForeignAuthor(author) {
		t.Fatalf("shipped author %q reported foreign", author)
	}
	if !ForeignAuthor("gentleman-programming") {
		t.Fatal("another tool's author was not reported foreign")
	}
	if ForeignAuthor("") || ForeignAuthor("   ") {
		t.Fatal("an empty author must stay unknown, never foreign")
	}
}

// The foreign rule is disabled when the embedded skill has no author, so every shipped skill has
// to carry one or the rule silently stops applying to it.
func TestEveryShippedSkillDeclaresAnAuthor(t *testing.T) {
	for _, name := range SkillNames() {
		body, err := fs.ReadFile(Skills(), name+"/SKILL.md")
		if err != nil {
			t.Fatalf("read %s/SKILL.md: %v", name, err)
		}
		if author := FrontmatterAuthor(body); author == "" {
			t.Errorf("%s declares no author; the foreign-skill rule cannot apply to it", name)
		}
	}
}
