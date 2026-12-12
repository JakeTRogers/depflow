package planfile

import (
	"fmt"

	"github.com/JakeTRogers/depflow/v3/internal/dependabot"
	"github.com/JakeTRogers/depflow/v3/internal/planner"
	"github.com/JakeTRogers/depflow/v3/internal/repo"
)

// Resolution is a plan file resolved against the open Dependabot PRs of its repository.
type Resolution struct {
	// Plan holds the picks that will be processed, in file order.
	Plan planner.Plan
	// Picked counts the file's pick lines, including picks that are not processed.
	Picked int
	// NotProcessed lists, in file order, the picks that are not processed because they are not
	// open Dependabot PRs. Blocked lists the other picks that are not processed.
	NotProcessed []int
	// Drifted lists the processed picks whose bucket changed since the plan was written.
	Drifted []BucketDrift
	// Blocked lists picks that became major updates after the plan was written. They are not
	// processed unless the file records them as [major], so a new major bump is never merged on
	// the strength of an approval given to a smaller one.
	Blocked []BucketDrift
	// Unlisted counts the open Dependabot PRs that the file does not list at all.
	Unlisted int
}

// BucketDrift is a picked PR whose current bucket differs from the bucket recorded for it in the
// plan file.
type BucketDrift struct {
	Number int
	// Was is the recorded bucket, which may name a bucket the planner no longer has.
	Was planner.Bucket
	Now planner.Bucket
}

// Resolve turns the pick lines of file into an ordered plan. Only open Dependabot PRs from prs
// can be picked, so a stale or hand-edited file can never cause an unexpected merge.
//
// The file must be for target. A repo line without a host, as older plan files have, is taken to
// be on target's host, so it matches on owner and name.
func Resolve(file File, target repo.Repository, prs []dependabot.PR) (Resolution, error) {
	fileRepository, err := repo.Parse(file.Repo, target.Host())
	if err != nil {
		return Resolution{}, fmt.Errorf("plan file repo line: %w", err)
	}
	if !fileRepository.Same(target) {
		return Resolution{}, fmt.Errorf("plan file is for %s but the target repository is %s; rerun with --repo %s or regenerate the plan", file.Repo, target, file.Repo)
	}

	byNumber := make(map[int]dependabot.PR, len(prs))
	for _, pr := range prs {
		byNumber[pr.Number] = pr
	}

	picks := file.Picks()
	res := Resolution{Picked: len(picks)}
	selected := make([]dependabot.PR, 0, len(picks))
	order := make([]int, 0, len(picks))
	recorded := make(map[int]planner.Bucket, len(picks))
	for _, entry := range picks {
		pr, ok := byNumber[entry.Number]
		if !ok {
			res.NotProcessed = append(res.NotProcessed, entry.Number)
			continue
		}
		selected = append(selected, pr)
		order = append(order, entry.Number)
		recorded[entry.Number] = entry.Bucket
	}

	for _, item := range planner.BuildOrdered(selected, order).Items {
		was := recorded[item.PR.Number]
		if was == "" || was == item.Bucket {
			res.Plan.Items = append(res.Plan.Items, item)
			continue
		}
		drift := BucketDrift{Number: item.PR.Number, Was: was, Now: item.Bucket}
		if item.Bucket == planner.BucketMajor {
			res.Blocked = append(res.Blocked, drift)
			continue
		}
		res.Drifted = append(res.Drifted, drift)
		res.Plan.Items = append(res.Plan.Items, item)
	}

	listed := make(map[int]bool, len(file.Entries))
	for _, entry := range file.Entries {
		listed[entry.Number] = true
	}
	for _, pr := range prs {
		if !listed[pr.Number] {
			res.Unlisted++
		}
	}

	return res, nil
}
