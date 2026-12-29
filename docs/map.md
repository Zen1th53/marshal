# The map of your project

The **Architecture** page in the Web window draws a map of your project's parts and how they depend on each other, directly from your source code.

*(The drawn map is in the Web window only. The terminal lists its parts and connections under **Actions → Architecture → Open the map**.)*

![A draft map of the project go-task/task, drawn from its code](img/map.png)

## Drawing the first map

Opening Marshal does not scan or index your project. When you want a map:

1. Open **Architecture** from the **M** menu (or the icon rail).
2. Click **Read the code**, if that button is there. It reads the files on your computer.
3. Click **Draw it from the code**. The model of the open conversation groups the files into parts.

Marshal reads real import statements from your source files in:
- **Go**
- **Python**
- **JavaScript** and **TypeScript**
- **Vue** and **Svelte**

An engine helps group those files into readable **parts** and **areas**, while the file lists and connections come straight from the code. **Every import between two parts is a connection on the map.** Where the files of one Go package stand in two parts, they use each other without an import; the map may not show such a use.

Some parts depend on each other without an import: a script starts a program, a package contains it, a page asks a server. When the engine names such a connection it is kept as a kind of its own. On the page it is a **dotted line**, and its details say **Stated, not proved by the code**. In the terminal it stands in a list of its own, **Said by the engine, not found in the code**. If the engine names a connection between two parts in the same language and the code has no such import, it is left out. You can also ask for a connection without an import when you change the map. A connection that Marshal leaves out is named with the reason when the drawing ends.

Code in a language whose imports Marshal does not read is on the map too, without lines of its own; the map says how many such files there are and of which kinds. Files whose imports could not all be followed are named.

Files that the engine forgets stand in a part named after their folder.

## Accepting or changing the map

A newly drawn map is a **draft** until you approve it:

- Click **Accept** to make it the accepted architecture of the project.
- If a part is split awkwardly or named wrong, click **Change it** (or **Change the map** on an accepted map), write what you want adjusted, and click **Draw it anew**.

Click **Revision** for details of the displayed map. In **History**, click **Open it** to see an earlier revision or **Compare** to see how it differs from the current map.

## Exploring and pointing to a place

![The whole map of go-task/task with one part chosen: what it is, what uses it, and the buttons to ask about it](img/map-part.png)

The map of a large project opens at a size at which its names can be read; drag it to see the rest. One line joins two parts, however many connections they have. Press it to see each of them, both ways.

Click any **part**, **connection**, or **area** on the map to open its details panel:

- For a part you see how many files it has and their names, and which parts it receives from and sends to. The page draws one level at a time. Open a part to see how its own files are connected with the parts inside it.
- On a part, click **Read what happens in it** to ask an engine for a short explanation of the functions and steps inside that part.
- Click **Ask the Marshal about this** to add the place to your next message. The engine then gets the files and the revision of what you chose, so you do not have to paste paths.
- On a part you can also write in the box beside it and click **Ask here** or **Give it to a worker**. Check the [Git requirements for workers](workers.md#before-the-first-worker) first.
- On a draft, **Ask for a change of this** asks for that part to be drawn differently.

In the toolbar above the map you can **Find a part**, open the **Code**, zoom (**- / Fit / +**) and switch to full screen. Click **Pick an area** below the map and draw a frame to choose several parts together. In the row **Show** below the map you switch **Connections**, **Problems**, **Functions** and **Areas** on and off.

If files of the place you gave to a worker change after it has begun and before its result is merged, a project that is [built as a tree](tree.md) asks you to choose the place again.

## Checking the code against the map

As your project changes, click **Compare with the code** in the toolbar. Marshal checks the current codebase against the accepted map and lists the differences under **Problems** (for example, new imports between parts or files outside the accepted structure), tracking each difference until it is resolved or the map is updated.
