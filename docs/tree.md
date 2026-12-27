# Building a project as a tree

Marshal can keep the code it builds in the shape of a tree: one root and branches below it. A branch is a folder that does one thing. The root uses its branches; a branch never uses the one beside it. A small file, `node.json`, in each new branch says what the branch is for; this guide calls it the card of the branch. (A branch of the tree is a folder. The Git branch of a worker is something else.)

You decide whether a project is built this way. **Until you say so, workers build exactly as in any other project.** Each choice is one click on a card, in the Web window or in the terminal.

Marshal follows imports in Go, Python, JavaScript, TypeScript, Vue and Svelte. What it cannot follow it lists as unknown.

## A new project

1. Start Marshal in an empty folder and write what you want made.
2. Marshal first plans the folders. The card shows the root, the first branches and what each is for. Nothing is written to your folder yet.

   ![The plan of a small shop: the root, three branches, Start this tree and Change the plan](img/tree-plan.png)

3. Click **Start this tree**, or **Change the plan** and write below what should be different. The plan stays there until the new one comes.

After **Start this tree** Marshal makes the folders with their cards and commits them. If the folder is not a Git repository yet, it becomes one. Then your request goes to the model you talk with, which hands the first work to a worker in one of the branches.

**A question takes long here.** As long as the folder has no code, Marshal first asks the engine for a plan, also when your message asks for nothing to be made. With Codex such an answer took 29 to 69 seconds in 1.1.0, and a message in a second conversation failed meanwhile. Send that one again when the first answer is there.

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

Your old code stays where it is, whichever you choose.

## Growing a branch

On **Architecture**, write what the new branch should do under **What should the branch do?** and click **Grow a branch**. In the terminal, click **Grow a branch** under **Actions → Architecture**. Marshal proposes its name and its place. If more than one place fits, it asks which one is meant, with a button for each; the one it recommends comes first. **Grow this branch** makes it, commits it and starts a worker in it. **Not now** makes nothing.

When the model you talk with, or a plan, wants to put work into a branch that is not there, Marshal asks you first with the same two buttons.

## Work in a tree

- **Workers make the changes.** The lead is told to leave the files of the project alone and to order a worker for each change. It is told so, not forced.
- **One worker in a branch at a time.** A second order for the same branch waits until the first result is merged or put aside, and says so.
- **A worker's result is checked.** If it changed files outside its branch, or its code reaches into a branch beside it, the work is refused with one sentence that names the file and the line, for example: “basket/index.js, line 1: basket points sideways to lists.” Breaks that were in your old code before are shown and do not stop the work. Refused work cannot be accepted or connected. You can decline it, or click **Send it back** on **Tasks**; a worker that goes on is told why it was refused.

  ![Refused work: the file, the line, and the buttons Decline and Review](img/tree-refused.png)

- **What Marshal could not follow** is shown as unclear, and you decide with the usual **Accept** or **Decline**.
- **A place you chose on the map** goes to the worker with your words. If the files there change before the result is merged, Marshal says **This place changed. Choose it again.** On the **Architecture** page click the part and then **Ask the Marshal about this**. In the terminal click **Open the map** and then the part. After that accept the work. If the work changed since the refusal, for example by a review, Marshal says so instead: look at it and choose the place once more.

The check looks at the result. Nothing holds a worker inside its branch while it runs: the worker has its own copy of the project, and only an accepted result reaches your branch.

## Connecting a branch

New code is often used by nothing yet. When a worker says that files outside its branch have to change for that, the finished work names these files and asks:

![Finished work that asks: Connect the branch or Keep separate](img/tree-connect.png)

- **Connect the branch:** an engine edits only the named files, in the worker's copy. It may also add or change a `node.json` in the branch or in a folder above it. While it writes, neither window offers to merge the work.
- **Keep separate:** nothing outside the branch is changed, and you can accept the work as it is.
- **Choose again** brings the two buttons back until you accept. Pressed while the engine still writes, it stops the engine.

**Read the changes before you accept.** A connection can consist of the card of the folder above only, and then nothing calls the new code yet. Order that as work of its own.

The connection is written on your branch as it is at that moment, so a second worker can be connected after the first was merged. If you connect several workers before you accept the first one, the others have to be connected again after it. A review that ends meanwhile does not undo a connection. A button that you saw before the work changed is refused, and you look at the latest version first.

Sometimes Marshal asks although the worker needs no connection. Then click **Keep separate** and accept the work.

## After a restart

The plan of a new tree, your choice, a proposed branch and the chosen place of a worker are still there when you open the project again. A study that was running has to be started again. Workers that were stopped are marked **Cut off** on **Tasks**, as in any project.
