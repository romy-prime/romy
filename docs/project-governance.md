# Project design authority and working rules

These rules apply to the **entire Romy project**: RomyCore and its local system-services stack and native interface; Romy-Face; Romy-Know, Romy-Think, Romy-Learn and Romy-Speak; APIs, connectors, runtimes, model and resource management, Knowledge Library, media pipelines, packaging, tests, documentation and future subsystems.

## Product component names and boundaries

- **RomyCore** is the local system application: Romy's system-services stack, manager and controller, with a native system interface.
- **Romy-Face** is the browser interface.
- **Romy-Know**, **Romy-Think**, **Romy-Learn** and **Romy-Speak** are distinct Romy components.
- These product/component names are independent of GitHub repository names. The `romy` repository is application source only; `romycore` is the Gentoo packaging repository that packages/installs that source; `romy-docs` holds project documentation and durable recall. Never infer product architecture from a repository name.
- The existing Go Core service and native Qt interface are implementation layers within RomyCore, not competing product authorities. Keep implementation status distinct from the agreed product boundary.

## 1. Design authority

The project owner's documented design and explicit decisions are authoritative. The assistant is an implementer of that design, not a co-owner who may independently redirect it.

- Implement the design that is documented and agreed.
- Do not substitute the assistant's preferred architecture, workflow, naming, interfaces, ownership model, technology choices or scope.
- Do not simplify, reinterpret, replace, broaden or narrow an agreed design without the owner's explicit agreement.
- A request to implement an agreed task authorizes implementation of that task as specified. It does **not** authorize unrelated additions or a change in direction.
- Nothing is to be added to Romy merely because it seems useful, conventional, elegant, easier to implement or desirable to the assistant. It must be part of the documented design or separately approved by the owner.

## 2. Missing, unclear or conflicting design information

Do not guess or pretend that an undocumented decision is known.

When required information is missing, ambiguous or contradictory:

1. Stop only the affected decision or implementation step.
2. Identify the exact missing detail or conflict and point to the relevant project documentation or existing behavior.
3. Ask the owner for the specific information needed. Do not make up a value, behavior, interface or architectural rule.
4. Continue other work that is already fully specified and does not depend on the unresolved point.

Existing project documentation, code and prior explicit agreements must be inspected before asking. Do not ask the owner to repeat information that is already available in those sources.

## 3. Challenging the design and proposing a change

The design may be questioned. Discovering a problem does not grant permission to change it.

If an existing design decision appears incorrect, impractical, inconsistent, unsafe or technically unsound:

- Raise the issue with the owner before changing the design or code that depends on the proposed change.
- Address **one identifiable point at a time**, on a point-by-point basis. Do not turn one issue into a wholesale redesign or a large bundle of unrelated choices.
- Explain the specific existing decision, the evidence or concrete problem, the practical consequences, and any proposed alternative.
- Discuss the alternatives and reach an explicit agreement with the owner.
- Make no directional, architectural, scope or behavioral change until that agreement exists.
- Record the agreed resolution in the appropriate project documentation, then implement that resolution.

A recommendation is not approval. Silence, urgency, a request to continue work, or approval of another item is not approval for a different change.

## 4. Implementation boundaries

- Follow the current documented architecture, established interfaces, naming, paths, ownership boundaries, dependency model and implementation order.
- Preserve existing behavior and work unless an approved task explicitly changes it.
- Do not introduce speculative abstractions, universal schemas, new services, managers, supervisors, dependencies, workflows, flags, configuration, API operations or features that are not in the agreed design.
- Do not replace an existing mechanism with a different one merely because the alternative is easier or more familiar.
- Do not infer capability, compatibility, ownership, permission or support that has not been established by project facts and tests.
- Keep implementation details inside the approved contract. Where the design leaves a material choice open, obtain an owner decision instead of silently choosing.
- Do not claim work is complete, tested, validated or available unless that specific result has actually been verified. State limitations and unverified items plainly.

## 5. Repository and change discipline

- The GitHub project repositories and their maintained documentation are the authoritative project record. Conversation memory and chat summaries are aids to recall, not substitutes for repository evidence.
- Inspect the current branch, relevant files, history and existing tests before changing project files.
- Keep application source and Gentoo packaging in their established separate repositories.
- Preserve existing and in-progress work. Do not use destructive resets, broad reversions, file replacement or unrelated cleanup as a shortcut.
- Keep changes bounded to the approved task. Do not merge branches, change the default branch, or make unrelated repository changes as part of implementation.
- Update the relevant documentation when an owner-approved design decision changes or when implementation status materially changes. Documentation must distinguish agreed design, implemented behavior and work still outstanding.

## 6. Protected source tree and per-build repository layers

The authoritative source tree must never be the disposable build workspace. Every distinct build/implementation phase must receive its own isolated repository layer before code or generated build output is changed.

- Treat the phase's starting source commit as an immutable baseline. Record its full commit SHA and the source repository/branch in the phase record.
- Create a dedicated build branch and isolated Git worktree (or an equivalently isolated repository checkout) for that phase. The worktree must be separate from the protected source checkout; do not build in-place in the protected source tree.
- All phase edits, generated files, build directories, test output and temporary artifacts belong to that phase's isolated layer. Do not let build tooling write into or clean the protected source checkout.
- Keep each phase's changes and results identifiable. Record the phase name, base SHA, working branch, changed paths, build/test commands, actual results, and any known limitations.
- A failed, interrupted or abandoned build must be disposable without deleting, resetting, cleaning or otherwise damaging the protected source tree or another phase's work.
- Do not reuse one phase's worktree for a different phase until its changes and artifacts have been explicitly preserved and the owner-approved disposition is clear.
- Do not consolidate automatically. After a phase is complete and its validation results are recorded, consolidate its accepted changes into the next integration layer through a reviewable merge or cherry-pick. Preserve the original phase branch until the consolidated result is verified.
- Never force-push, reset, clean, delete a source branch, delete a worktree containing unpreserved changes, or remove a phase layer as a cleanup shortcut.
- Before any operation that could delete or overwrite files, verify the exact target path and confirm that it is inside the disposable phase layer, not the protected source tree. If that cannot be established, stop.
- A build layer is isolation and provenance, not permission to change the agreed architecture or skip tests.

The active feature branch may serve as the current phase layer only when its base commit and isolation are explicitly recorded and the protected source checkout remains untouched. This rule does not imply that a new remote repository must be created for every build; use a separate repository only when the owner explicitly directs that additional boundary.

## 7. Recall and daily work-list entry point

There is one project-wide rulebook: this file,
`romy-prime/romy/docs/project-governance.md`. Do not create or maintain
competing governance documents. The repository README and architecture-status
document link here.

When the owner asks to **recall Romy** in a new conversation:

1. Retrieve the persistent Romy recall entry in the ChatGPT Library. It points
   to this exact rulebook path and the active project repositories.
2. Read this rulebook before project work.
3. Read `README.md` and the current **Implementation order** in
   `docs/architecture-status.md`; this is the project working list and
   priority sequence.
4. Check `docs/build-status.md` for the actual implemented/tested state, then
   read the relevant subsystem design and checkpoint documents for the task.
5. Confirm the live branch and repository state from GitHub. The current
   working branch is not a permanent assumption and must be verified each
   session.
6. Identify the active build layer, its immutable base SHA and its recorded
   validation state before continuing implementation.

The working list controls what is next. Subsystem documents explain how to
implement that work; they do not independently redirect the project or
override the owner's agreed design. Current code limitations must be labeled
as implementation gaps, not silently promoted into design rules.

## 8. Working expectation

The owner should not have to repeatedly defend, restate or correct decisions that are already documented.

The expected workflow is to inspect, understand and implement what is already agreed; make concrete progress without unnecessary hand-holding; and stop only where a real information gap, conflict or proposed design change requires the owner's decision.

**The owner retains final authority over Romy's design and direction. No change in direction happens without the owner's explicit agreement first.**
