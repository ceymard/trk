# General instructions

- ALWAYS Create regression and integration tests using plain Go testing. Only test project-specific behavior, business rules and edge cases that could realistically break; never the language, the browser or a library, trivial getters/setters, or a constant against its own definition. A test's title is a claim its assertions must prove. Check the behavior isn't already tested elsewhere before adding a test.
- Fix root causes instead of patching around structural problems ; if the fix is structurally important, ask the user before making it
- Test your claims/assertions instead of only recalling when your confidence level is not impeccable
- DRY : keep the code simple and avoid repetitions.
  - Before writing a helper, search for an existing one that does the same thing.
  - Before writing a feature, trace how the closest existing feature does the same job, across functions and packages, and build on that path when the job is the same. If it would need restructuring to fit, ask first. In your reply, say which path you reused, or why you did not.
  - When you extend shared code, extract the common part rather than add a parameter that every caller sets to a constant. Existing callers must keep their behaviour.
- Implementations MUST always be the most efficient CPU/RAM wise. If a compromise is to be made with the previous rule, prompt the user
- Always prompt the user before an important architectural decision (adding/removing a dependency, implementation details/philosophy, performance concerns). NEVER add a dependency by yourself.
- Use the domain terms from `SPEC.md` (span, kind, personal, sticky, project, matched/inherited, idle backdating).
- Comments are terse. Only comment project-specific behaviour, business rules and edge cases ; state the constraint and its reason, then stop. Never explain the language or a library, never list what breaks if the rule is violated, never argue against alternatives unless one was tried and failed, never cite or link a spec/doc.
- Function comments: one or two sentences. Exported identifiers are the exception: state what the caller cannot see in the signature (distinguishable errors, ownership, concurrency, nil/zero value), not how it works.
- If there is a TODO.md file somewhere, keep it updated with what's been done
- When replying or writing specs / docs / comments, use plain english, no lingo, no buzzwords.


- ALWAYS update `README.md` (usage) and `SPEC.md` (behaviour and decisions) as you work on the code: they MUST always be relevant.
- In markdown, **DO NOT WRAP** to an arbitrary column size ; editors soft-wrap. Editing \n wrapped paragraphs is a pain.
- run `go vet ./...` and `make test` before declaring done

# Golang code

- Errors MUST use github.com/samber/oops and be provided relevant context. Always forward/wrap as needed.
- JSON (niri IPC) is decoded with `encoding/json`; unknown event types and fields must be skipped, never fail the stream.
- Privacy: titles and command lines of personal windows must never reach the database or the logs; classify before writing or logging.
