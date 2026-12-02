package script

// The scripting API the multipage template calls, named as the renderer
// the template was written for names it, so the template runs unchanged:
// the global object whose registerPostLayoutFunc queues a function to
// run after each layout, and the element method that reports the boxes
// an element produced on the pages.
const (
	apiGlobal   = "Prince"
	boxesMethod = "getPrinceBoxes"
)
