// Package cache manages topic folders, their libraries and local routing indexes.
package cache

type Topic struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ParentID    string `json:"parentID"`
	Revision    int    `json:"revision"`
	Cadence     string `json:"cadence"`
	RateLimit   string `json:"rateLimit"`
	Refreshed   string `json:"refreshed"`
	Indexed     string `json:"indexed"`
	IndexState  string `json:"indexState"`
	Path        string `json:"path"`
	SourceCount int    `json:"sourceCount"`

	IndexArtifactError string `json:"-"`
}

type Source struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
	Timestamp string `json:"timestamp"`
	Note      string `json:"note"`
	File      string `json:"file"`
	Image     string `json:"image"`

	Video *VideoDerivatives `json:"videoDerivatives,omitempty"`
}

type Request struct {
	Action        string `json:"action"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	ParentID      string `json:"parentID"`
	Cadence       string `json:"cadence"`
	RateLimit     string `json:"rateLimit"`
	Title         string `json:"title"`
	Kind          string `json:"kind"`
	Reference     string `json:"reference"`
	Timestamp     string `json:"timestamp"`
	Note          string `json:"note"`
	Path          string `json:"path"`
	ImagePath     string `json:"imagePath"`
	RenderedText  string `json:"-"`
	KeepCadence   bool   `json:"keepCadence"`
	KeepRateLimit bool   `json:"keepRateLimit"`

	VideoOutput *GeneratedVideo `json:"-"`
}

type Snapshot struct {
	Topics     []Topic  `json:"topics"`
	Sources    []Source `json:"sources"`
	Index      string   `json:"index"`
	SelectedID string   `json:"selectedID"`
	Message    string   `json:"message"`
	ExportPath string   `json:"exportPath,omitempty"`
}
