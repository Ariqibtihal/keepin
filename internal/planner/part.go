package planner

// Ranged reports an option whose files Keepin asks for itself, so that a
// part of it is had alone where the server and the file allow it. What
// yt-dlp transfers comes whole.
func (o Option) Ranged() bool {
	for _, st := range o.Streams {
		if st.Fetcher != "" {
			return false
		}
	}
	return true
}
