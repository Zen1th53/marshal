# Building a project as a tree

Marshal can keep the code it builds in the shape of a tree: one root and branches below it. A branch is a folder that does one thing. The root uses its branches; a branch never uses the one beside it. A small file, `node.json`, in each new branch says what the branch is for; this guide calls it the card of the branch. (A branch of the tree is a folder. The Git branch of a worker is something else.)

You decide whether a project is built this way. **Until you say so, engines are told nothing about trees and build exactly as in any other project.** Each choice is one click on a card, in the Web window or in the terminal.

Marshal follows imports in Go, Python, JavaScript, TypeScript, Vue and Svelte. What it cannot follow it lists as unknown.

## A new project

1. Start Marshal in a folder without code and write. A folder that holds only documents counts too. Every message is answered like any other: a question gets its answer, and a small script is simply written.
2. When something larger is to be built, the model you talk with asks Marshal for a plan of the folders. You can ask for it yourself: click **Plan this as a tree**. The card shows the root, the first branches and what each is for. Nothing is written to your folder yet.

   ![The plan of a small shop: the root, three branches, Start this tree and Change the plan](img/tree-plan.png)

3. Click **Start this tree**, or **Change the plan** and write below what should be different. The plan stays there until the new one comes. Only the next message in the conversation of the plan is taken as the change.

After **Start this tree** Marshal makes the folders with their cards and commits them. If the folder is not a Git repository yet, it becomes one. Then your request goes to the model you talk with. It can write the first files itself or hand the work to workers in the branches. If Marshal ends in the middle of this, the card is there again after the next start, and the same click goes on.

The plan stops nothing: you can go on talking while it is made or waits, also in another conversation.

## A project that is there already

Opening a project reads none of its code. In a project with code Marshal shows an offer: **Study this project** or **Not now**. **Not now** is remembered; you can still start a study on the **Architecture** page. An offer that you did not answer is shown again after a restart.

A study reads your code with the engine and shows how far it is. **Stop** ends it. Your files are not changed. Then Marshal proposes one way:

| What the study found | What Marshal proposes |
|---|---|
| Folders that keep to a tree already, or nearly | **Keep it a tree** |
| Folders that reach into each other | **Grow new features as new branches** |
| Code that is not divided yet | **Start a root and the first branches** |

- **Why this way?** shows what the proposal rests on.
- **Show tree breaks** lists the places, with file and line.
- **Leave it as it is** changes nothing: work goes on as before.
- **Study again** repeats the study.
- When Marshal cannot read the imports of most of your code, such as Java or Rust, it says so and proposes nothing else.
- When the study is read but the map could not be drawn, what was found stays, and Marshal offers to study again.

Your old code stays where it is, whichever you choose.

## Growing a branch

On **Architecture**, write what the new branch should do under **What should the branch do?** and click **Grow a branch**. In the terminal, click **Grow a branch** under **Actions → Architecture**. Marshal proposes its name and its place. Files and folders that you name in the order decide where it belongs. If more than one place fits, it asks which one is meant, with a button for each and **Not now**; the one it recommends comes first. **Grow this branch** makes it, commits it and starts a worker in it. **Not now** makes nothing.

When the model you talk with, or a plan, wants to put work into a branch that is not there, Marshal asks you first with the same two buttons.

## Work in a tree

- **The model you talk with is free.** It may change files and run commands itself, under its permission mode, and is told the rules of the tree so that its own code follows them. It hires workers for large work, for work that can run side by side, or when you ask for it.
- **Everyone it hires is told the rules.** Workers, planners, reviewers and the engine that connects a branch get the rules of the tree and the branch they work for with their order.
- **One worker in a branch at a time.** A second order for the same branch waits until the first result is accepted or declined, and says so. It then begins with the files as they are.
- **A worker's result is checked.** If it changed files outside its branch, or its code reaches into a branch beside it, Marshal sends it back once by itself. You see one line, for example “Sent back to be fixed: basket/index.js, line 1 points sideways to lists.”, and **Stop** beside it.
- **Then you decide.** If the result still breaks a rule, the card lists each place with file and line, and you choose with one click: **Accept** merges it as it is, and the map keeps a note of the break; **Fix again** sends it back once more, with words of yours if you want; **Decline** puts it aside. The folder of a branch that was grown for this work goes too when nothing else was put into it.
- **Your order decides.** Files and folders that you name in the order belong to that work, wherever they are. If Marshal sent the work back and something that you ordered was taken out, the card says so. **Send it back, I ordered it** on the Web asks for it again; in the terminal use **Send it back with a word**. Breaks that were in your old code before are shown and stop nothing.
- **A change in a branch beside it** that a worker asks for is named on its card before you accept. Marshal does not make that change by itself. Order it as well, or a part of the work may do nothing.
- **What Marshal could not follow** is shown as unclear, and you decide with the usual **Accept** or **Decline**.
- **A place you chose on the map** goes to the worker with your words. If the files there change before the result is merged, Marshal says **This place changed. Choose it again.** On the **Architecture** page click the part and then **Ask the Marshal about this**. In the terminal click **Open the map** and then the part. After that accept the work. If the work changed since the refusal, for example by a review, Marshal says so instead: look at it and choose the place once more.

The check looks at the result. Nothing holds a worker inside its branch while it runs: the worker has its own copy of the project, and only an accepted result reaches your branch.

## Connecting a branch

New code is often used by nothing yet. When a worker says that files outside its branch have to change for that, the finished work names these files and asks:

![Finished work that asks: Connect the branch or Keep separate](img/tree-connect.png)

- **Connect the branch:** an engine writes the card of the folder above and the smallest call that uses the new code, in the worker's copy. If the branch gives a function other inputs, it also changes the calls that would not compile any more, and the card names those files. While it writes, neither window offers to merge the work.
- **Keep separate:** nothing outside the branch is changed, and you can accept the work as it is.
- **Choose again** brings the two buttons back until you accept. Pressed while the engine still writes, it stops the engine.

It is not asked when nothing has to be connected. When you accept work that breaks a rule and also wants to be connected, the question about the connection comes after your first **Accept**.

When the branch is connected, the card shows what the engine said about it. In a Go project, and in a TypeScript project that has `tsc` installed, Marshal then checks that the project still builds. If it does not, the engine gets one more try; after that the card shows the error and you decide. For other languages the card says that this was not checked. In a project with several languages it names the one that nobody compiled. Finished work without a connection is compiled in the same way, and its card says when your branch would not build with it.

**Read the changes before you accept.** Marshal looks for the new call in the files that were named, and says so when it finds none. Outside Go it can miss an unusual one: when the call is there all the same, click **Keep separate**, accept, and order the call as work of its own.

The connection is written on your branch as it is at that moment, so a second worker can be connected after the first was merged. If you connected both before and the second connection does not fit any more, Marshal writes it again by itself when you accept, and says on the card that nothing is merged yet; look at it and accept once more. A review that ends meanwhile does not undo a connection. A button that you saw before the work changed is refused, and you look at the latest version first.

## After a restart

The plan of a new tree, your choice, a proposed branch and the chosen place of a worker are still there when you open the project again. A study that was running has to be started again. Workers that were stopped are marked **Cut off** on **Tasks**, as in any project.
