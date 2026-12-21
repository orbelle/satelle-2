package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const ServiceTagPrefix = "service:"

var serviceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func ValidServiceName(s string) bool { return serviceName.MatchString(s) }

func ServiceTags(tags []string) []string {
	var out []string
	for _, tag := range tags {
		if name, ok := strings.CutPrefix(tag, ServiceTagPrefix); ok {
			out = append(out, name)
		}
	}
	return out
}

func ServiceOf(tags []string) string {
	if given := ServiceTags(tags); len(given) == 1 {
		return given[0]
	}
	return ""
}

func ServiceTagList(services []string) string {
	out := make([]string, len(services))
	for i, s := range services {
		out[i] = ServiceTagPrefix + s
	}
	return strings.Join(out, ", ")
}

func CheckServiceTags(member string, services, tags []string) error {
	given := ServiceTags(tags)
	switch {
	case len(services) == 0 && len(given) != 0:
		return fmt.Errorf("member %q declares no services, so its stories carry no service tag: remove %s", member, ServiceTagList(given))
	case len(services) == 0:
		return nil
	case len(given) == 0:
		return fmt.Errorf("a story of member %q carries exactly one service tag and this one has none: add one of %s", member, ServiceTagList(services))
	case len(given) > 1:
		return fmt.Errorf("a story of member %q carries exactly one service tag and this one has %d (%s): keep one of %s", member, len(given), ServiceTagList(given), ServiceTagList(services))
	case !slices.Contains(services, given[0]):
		return fmt.Errorf("service %q is not one of member %q's services: use one of %s", given[0], member, ServiceTagList(services))
	}
	return nil
}

func diagnoseMemberServices(name string, m Member) []Diagnostic {
	var out []Diagnostic
	seen := map[string]bool{}
	for i, service := range m.Services {
		loc := fmt.Sprintf("members.%s.services[%d]", name, i)
		switch {
		case !ValidServiceName(service):
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("service %q is not a plain label", service),
				"no story could carry it as service:"+service, "use letters, digits and . _ -, starting with a letter or digit, such as hub"))
		case seen[service]:
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("service %q is listed twice", service),
				"the member's services are ambiguous", "list each service once"))
		}
		seen[service] = true
	}
	return out
}
