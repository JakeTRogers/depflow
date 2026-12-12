package githubcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// DependabotAlert is an open Dependabot security alert.
type DependabotAlert struct {
	Ecosystem string `json:"ecosystem"`
	Package   string `json:"package"`
	Severity  string `json:"severity"`
}

const alertsJQ = ".[] | {ecosystem: .dependency.package.ecosystem, package: .dependency.package.name, severity: .security_advisory.severity}"

// ListOpenDependabotAlerts returns the repository's open Dependabot alerts. Reading alerts needs
// access to them, so callers should expect permission errors for repositories the user does not
// administer.
func (c *client) ListOpenDependabotAlerts(ctx context.Context, repository repo.Repository) ([]DependabotAlert, error) {
	args, err := apiArgs(repository, "dependabot/alerts?state=open&per_page=100")
	if err != nil {
		return nil, fmt.Errorf("listing Dependabot alerts: %w", err)
	}
	args = append(args, "--paginate", "--jq", alertsJQ)

	output, err := c.exec.Run(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("listing Dependabot alerts: running gh %s: %w", commandSummary(args), err)
	}

	// --paginate with --jq prints one JSON object per line across all pages.
	var alerts []DependabotAlert
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var alert DependabotAlert
		if err := decoder.Decode(&alert); errors.Is(err, io.EOF) {
			return alerts, nil
		} else if err != nil {
			return nil, fmt.Errorf("decoding Dependabot alerts: %w", err)
		}
		alerts = append(alerts, alert)
	}
}
