package githubcli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// firstCommitBatchSize bounds the pull requests asked for in one GraphQL query. Each asks for a
// single commit, so a batch stays far below GitHub's node limit, which `gh pr list --json commits`
// exceeds at 100 pull requests.
const firstCommitBatchSize = 100

// FirstCommitMessages returns the message of the first commit of each pull request in numbers,
// keyed by number. A pull request GitHub returns no commit for is left out. An empty repo uses
// the repository gh infers, but queries gh's default host, so callers that know the host should
// pass HOST/OWNER/REPO.
func (c *client) FirstCommitMessages(ctx context.Context, repo string, numbers []int) (map[int]string, error) {
	repoArgs, err := graphqlRepositoryArgs(repo)
	if err != nil {
		return nil, fmt.Errorf("reading first commit messages: %w", err)
	}

	messages := make(map[int]string, len(numbers))
	for start := 0; start < len(numbers); start += firstCommitBatchSize {
		batch := numbers[start:min(start+firstCommitBatchSize, len(numbers))]
		args := append([]string{"api", "graphql", "-f", "query=" + firstCommitQuery(batch)}, repoArgs...)

		var response struct {
			Data struct {
				Repository map[string]*struct {
					Commits struct {
						Nodes []struct {
							Commit struct {
								Message string `json:"message"`
							} `json:"commit"`
						} `json:"nodes"`
					} `json:"commits"`
				} `json:"repository"`
			} `json:"data"`
		}
		if err := c.runJSON(ctx, &response, args...); err != nil {
			return nil, fmt.Errorf("reading first commit messages: %w", err)
		}

		for _, number := range batch {
			pullRequest := response.Data.Repository[firstCommitAlias(number)]
			if pullRequest == nil || len(pullRequest.Commits.Nodes) == 0 {
				continue
			}
			messages[number] = pullRequest.Commits.Nodes[0].Commit.Message
		}
	}
	return messages, nil
}

func firstCommitQuery(numbers []int) string {
	var builder strings.Builder
	builder.WriteString("query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) {")
	for _, number := range numbers {
		fmt.Fprintf(&builder, " %s: pullRequest(number: %d) { commits(first: 1) { nodes { commit { message } } } }", firstCommitAlias(number), number)
	}
	builder.WriteString(" } }")
	return builder.String()
}

func firstCommitAlias(number int) string {
	return "pr" + strconv.Itoa(number)
}

var errRepoFormat = errors.New("repo must be in OWNER/REPO or HOST/OWNER/REPO format")

// graphqlRepositoryArgs passes repo to a gh api graphql query as its $owner and $name variables.
func graphqlRepositoryArgs(repo string) ([]string, error) {
	switch strings.Count(repo, "/") {
	case 0:
		if repo != "" {
			return nil, errRepoFormat
		}
		return []string{"-F", "owner={owner}", "-F", "name={repo}"}, nil
	case 1:
		parts := strings.SplitN(repo, "/", 2)
		return []string{"-f", "owner=" + parts[0], "-f", "name=" + parts[1]}, nil
	case 2:
		parts := strings.SplitN(repo, "/", 3)
		return []string{"--hostname", parts[0], "-f", "owner=" + parts[1], "-f", "name=" + parts[2]}, nil
	default:
		return nil, errRepoFormat
	}
}
