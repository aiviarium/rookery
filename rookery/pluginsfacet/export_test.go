package pluginsfacet

// SetGitHub points sources that follow GitHub releases at a fake GitHub,
// with env added to git's (such as a url.*.insteadOf that maps the
// repository to a local one), until the returned func runs.
func SetGitHub(api, downloads string, env ...string) func() {
	githubAPI, githubDownloads, gitEnv = api, downloads, env
	return func() { githubAPI, githubDownloads, gitEnv = "", "", nil }
}
