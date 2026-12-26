package cvimport

import (
	"slices"
	"strings"
	"testing"
)

// brokenNames are names of several words that a narrow column breaks into two lines.
var brokenNames = []string{"GitLab CI", "GitLab CI/CD", "GitHub Actions", "GitHub Copilot", "Azure DevOps", "Google Cloud", "Google Cloud Platform", "Amazon Web Services", "Spring Boot", "SQL Server", "Power BI",
	"React Native", "Ruby on Rails", "Apache Kafka", "Apache Airflow", "Active Directory", "Visual Studio Code", "VMware vSphere", "Microsoft Azure", "Claude Code", "Argo CD", "Red Hat Enterprise Linux", "Elastic Stack", "Jenkins Pipelines",
	"Angular Material", "Node.js", "SAP HANA", "Docker Compose", "Docker Swarm", "Azure Functions", "AWS Lambda", "Android Studio", "Windows Server", "Oracle Database", "Vue Router", "Tailwind CSS", "Unity Catalog", "Entity Framework", "Kotlin Multiplatform", "Terraform Cloud"}

func TestNamesOverALineBreak(t *testing.T) {
	for _, name := range brokenNames {
		words := strings.Fields(name)
		for i := 1; i < len(words); i++ {
			a, b := strings.Join(words[:i], " "), strings.Join(words[i:], " ")
			for _, wrapped := range []bool{false, true} { // as text, and as a file tells that a line goes on
				l := plainLayout("Max Mustermann\n\nSkills\nPython, Git, " + a + "\n" + b + ", Helm, Rust\n")
				l.Lines[len(l.Lines)-1].Wrapped = wrapped
				if got := ParseLayout(l).Profile.Skills; !slices.ContainsFunc(got, func(s string) bool { return skillID(s) == skillID(name) }) || slices.Contains(got, b) && !strings.Contains(b, " ") {
					t.Errorf("%q broken before %q, wrapped %v: %q", name, b, wrapped, got)
				}
			}
		}
	}
	// Two names stay two.
	for _, pair := range [][2]string{{"Docker", "Kubernetes"}, {"Java", "Python"}, {"Git", "Jenkins"}, {"AWS", "Terraform"}, {"React", "TypeScript"}, {"Linux", "Ansible"}} {
		got := ParseAll("Max Mustermann\n\nSkills\nKafka, " + pair[0] + "\n" + pair[1] + ", Rust\n").Profile.Skills
		if !slices.Contains(got, pair[0]) || !slices.Contains(got, pair[1]) {
			t.Errorf("%v became %v", pair, got)
		}
	}
}
