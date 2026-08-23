package comments

// Sort order for comments.
const (
	SortByPopular = 0
	SortByRecent  = 1
)

// Options controls a comment download.
type Options struct {
	SortBy   int     // SortByPopular or SortByRecent
	Language string  // optional hl override (e.g. "en", "ru")
	Limit    int     // stop after N comments (0 = unlimited)
	Sleep    float64 // seconds to wait between continuation pages (politeness)

	// Concurrency is how many reply subtrees of a page are fetched at once
	// (0 or 1 = strictly sequential). It does not affect output order: replies
	// are always emitted right after their parent comment, in page order.
	Concurrency int
}

// Comment is a single scraped comment.
type Comment struct {
	Cid        string  `json:"cid"`
	Text       string  `json:"text"`
	Time       string  `json:"time"`
	Author     string  `json:"author"`
	Channel    string  `json:"channel"`
	Votes      string  `json:"votes"`
	Replies    string  `json:"replies"`
	Photo      string  `json:"photo"`
	Heart      bool    `json:"heart"`
	Reply      bool    `json:"reply"`
	TimeParsed float64 `json:"time_parsed,omitempty"`
	Paid       string  `json:"paid,omitempty"`
}
