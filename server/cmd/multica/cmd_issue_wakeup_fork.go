// This file belongs to the mouse9527/multica fork (not present upstream): M-274.

package main

// issueWakeupOriginatorHelp is appended to the help of `issue wakeup create`
// and `update`. The server refuses both with 403 when the calling run has no
// human originator, which is by design for runs that descend from a Super
// Agent event batch.
const issueWakeupOriginatorHelp = " Creating or updating an issue wakeup requires the calling run to have a human originator (a person whose action started the chain of runs)." +
	" A chain that started from a Super Agent event batch has none, and the server refuses with 403 \"a human originator is required\"." +
	" In that case, have the Super Agent conversation set a chat wakeup (`multica chat wakeup create --at` or `--after`), or ask a person in the workspace to create the wakeup, or to mention the assignee on the issue directly."
