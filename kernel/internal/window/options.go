package window

type Options struct {
	Title string
	URL   string
	Data  string // folder for the browser's cache and the window's position
	// Link opens a link that leads out of the app.
	Link func(url string)
}
