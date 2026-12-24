// Package all links every built-in plugin package into the binary. cmd/wf imports
// this package for its side effects; a plugin that is not listed here is not in
// the compiled registry.
package all

import (
	_ "github.com/crayonlu/wonderful/internal/wfapproval"
	_ "github.com/crayonlu/wonderful/internal/wfask"
	_ "github.com/crayonlu/wonderful/internal/wfattach"
	_ "github.com/crayonlu/wonderful/internal/wfcodemode"
	_ "github.com/crayonlu/wonderful/internal/wfcontext"
	_ "github.com/crayonlu/wonderful/internal/wfcontext/tokens"
	_ "github.com/crayonlu/wonderful/internal/wfcontinue"
	_ "github.com/crayonlu/wonderful/internal/wfcontrol"
	_ "github.com/crayonlu/wonderful/internal/wfcredentials"
	_ "github.com/crayonlu/wonderful/internal/wfengine"
	_ "github.com/crayonlu/wonderful/internal/wffs"
	_ "github.com/crayonlu/wonderful/internal/wfhooks"
	_ "github.com/crayonlu/wonderful/internal/wfmcp"
	_ "github.com/crayonlu/wonderful/internal/wfmemory"
	_ "github.com/crayonlu/wonderful/internal/wfoutput"
	_ "github.com/crayonlu/wonderful/internal/wfplan"
	_ "github.com/crayonlu/wonderful/internal/wfprompt"
	_ "github.com/crayonlu/wonderful/internal/wfprovider"
	_ "github.com/crayonlu/wonderful/internal/wfredact"
	_ "github.com/crayonlu/wonderful/internal/wfrewind"
	_ "github.com/crayonlu/wonderful/internal/wfsandbox"
	_ "github.com/crayonlu/wonderful/internal/wfschedule"
	_ "github.com/crayonlu/wonderful/internal/wfsearch"
	_ "github.com/crayonlu/wonderful/internal/wfsessearch"
	_ "github.com/crayonlu/wonderful/internal/wfsession"
	_ "github.com/crayonlu/wonderful/internal/wfshell"
	_ "github.com/crayonlu/wonderful/internal/wfskill"
	_ "github.com/crayonlu/wonderful/internal/wfsubagent"
	_ "github.com/crayonlu/wonderful/internal/wfteam"
	_ "github.com/crayonlu/wonderful/internal/wftool"
	_ "github.com/crayonlu/wonderful/internal/wfweb"
	_ "github.com/crayonlu/wonderful/internal/wfworkflow"
)
