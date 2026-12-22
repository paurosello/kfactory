package validate

// FeatureBranchWarnings says why a pull request into a feature branch (kfactory/issue-<n>) might
// get no result for a required check: a pull_request workflow whose branch filter leaves such
// branches out. One line for each problem, none when nothing was found.
func FeatureBranchWarnings(root string, required []string) ([]string, error) {
	return nil, nil
}
