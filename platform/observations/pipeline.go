package observations

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/kkjorsvik/launchpad/platform/domain"
)

var pipelineRepository = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
var pipelineDisplay = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._:/#-]{0,127}$`)
var pipelineNumber = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
var pipelinePath = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,511}$`)

// ValidatePipelineReference accepts only bounded display fields and optional
// navigation on the registered source's exact hostname. No network access
// occurs, and neither URL nor other metadata establishes pipeline identity.
func ValidatePipelineReference(source domain.MachineSource, p domain.ExternalPipelineReference) error {
	bad := domain.ErrInvalidObservation
	if !pipelineRepository.MatchString(p.Repository) || !cleanPipelinePath(p.Repository) || !pipelineNumber.MatchString(p.Number) ||
		(p.Workflow != "" && !pipelineDisplay.MatchString(p.Workflow)) ||
		(p.Label != "" && !pipelineDisplay.MatchString(p.Label)) {
		return bad
	}
	if p.URL == "" {
		return nil
	}
	if len(p.URL) > 768 || strings.ContainsAny(p.URL, "%?#\\") {
		return bad
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Hostname() != source.Instance ||
		(u.Host != source.Instance && u.Host != source.Instance+":443") ||
		!pipelinePath.MatchString(u.Path) || !cleanPipelinePath(strings.TrimPrefix(u.Path, "/")) || u.String() != p.URL {
		return bad
	}
	return nil
}

func cleanPipelinePath(path string) bool {
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}
