package githubcli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// firstCommitBatchSize bounds the pull requests asked for in one GraphQL query. Each asks for a
// single commit, so a batch stays far below GitHub's node limit, which `gh pr list --json commits`
// exceeds at 100 pull requests.
const firstCommitBatchSize = 100

// FirstCommitMessages returns the message of the first commit of each pull request in numbers,
// keyed by number. A pull request GitHub returns no commit for is left out.
func (c *client) FirstCommitMessages(ctx context.Context, repository repo.Repository, numbers []int) (map[int]string, error) {
	repositoryArgs, err := apiArgs(repository, graphqlEndpoint)
	if err != nil {
		return nil, fmt.Errorf("reading first commit messages: %w", err)
	}

	messages := make(map[int]string, len(numbers))
	for start := 0; start < len(numbers); start += firstCommitBatchSize {
		batch := numbers[start:min(start+firstCommitBatchSize, len(numbers))]
		args := append(slices.Clone(repositoryArgs), "-f", "query="+firstCommitQuery(batch))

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
