// An engine for trials that plays a script instead of asking a model.
//
// Address: engines/played
//
// It is a small agent in this process that speaks ACP over pipes, so everything from the
// session upward is what a real engine has. The format of a script stands in the comment
// of engines/played/script. Two scripts are files of this node:
//
//   - walk.play plays everything that an engine can do, each by a word in the message:
//     ask, edit, run, long, fail, limit, todo, remember, lookup, worker;
//   - quiet.play only gives short plain answers.
//
// Stage.Read writes one of these two out when the place that it is given has its name and
// nothing is there yet.
package played
