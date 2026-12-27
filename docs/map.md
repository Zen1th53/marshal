# The map of your project

> This page covers [unreleased 1.1.0 on `main`](README.md). The installer gives you 1.0.8.

The **Architecture** page in the Web window draws a map of your project's parts and how they depend on each other, directly from your source code.

*(The drawn map is in the Web window only.)*

![An accepted map of a small shop](img/map.png)

## Drawing the first map

Opening Marshal does not scan or index your project. When you want a map:

1. Open **Architecture** from the **M** menu (or the icon rail).
2. Click **Draw it from the code**.

Marshal reads real import statements from your source files in:
- **Go**
- **Python**
- **JavaScript** and **TypeScript**
- **Vue** and **Svelte**

An engine helps group those files into readable **parts** and **areas**, while the file lists and connections come straight from the code. A connection that the engine names and the code does not have is left out; only one between two languages, such as a page that asks a server, can come from the engine, and then it says so. Files that the engine forgets stand in a part named after their folder.

## Accepting or changing the map

A newly drawn map is a **draft** until you approve it:

- Click **Accept** to make it the accepted architecture of the project.
- If a part is split awkwardly or named wrong, click **Change it** (or **Change the map** on an accepted map), write what you want adjusted, and click **Draw it anew**.

Click **Revision** for details of the displayed map. In **History**, click **Open it** to see an earlier revision or **Compare** to see how it differs from the current map.

## Exploring and pointing to a place

Click any **part**, **connection**, or **area** on the map to open its details panel:

- For a part you see how many files it has, and which parts it receives from and sends to.
- On a part, click **Read what happens in it** to ask an engine for a short explanation of the functions and steps inside that part.
- Click **Ask the Marshal about this** to add the place to your next message. The engine then gets the files and the revision of what you chose, so you do not have to paste paths.
- On a part you can also write in the box beside it and click **Ask here** or **Give it to a worker**. Check the [Git requirements for workers](workers.md#before-the-first-worker) first.
- On a draft, **Ask for a change of this** asks for that part to be drawn differently.

In the toolbar above the map you can **Find a part**, zoom (**- / Fit / +**) and switch to full screen. In the row **Show** below the map you switch **Connections**, **Problems**, **Functions** and **Areas** on and off.

If files of the place you gave to a worker change before its result is merged, a project that is [built as a tree](tree.md) asks you to choose the place again.

## Checking the code against the map

As your project changes, click **Compare with the code** in the toolbar. Marshal checks the current codebase against the accepted map and lists the differences under **Problems** (for example, new imports between parts or files outside the accepted structure), tracking each difference until it is resolved or the map is updated.
