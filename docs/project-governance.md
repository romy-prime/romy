# Project design authority and working rules

These rules apply to the **entire Romy project**: Core, Manager, Studio, APIs, connectors, runtimes, model and resource management, Knowledge Library, media pipelines, packaging, tests, documentation and future subsystems. They are not limited to the connector work.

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

## 6. Recall and daily work-list entry point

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

The working list controls what is next. Subsystem documents explain how to
implement that work; they do not independently redirect the project or
override the owner's agreed design. Current code limitations must be labeled
as implementation gaps, not silently promoted into design rules.

## 7. Working expectation

The owner should not have to repeatedly defend, restate or correct decisions that are already documented.

The expected workflow is to inspect, understand and implement what is already agreed; make concrete progress without unnecessary hand-holding; and stop only where a real information gap, conflict or proposed design change requires the owner's decision.

**The owner retains final authority over Romy's design and direction. No change in direction happens without the owner's explicit agreement first.**
