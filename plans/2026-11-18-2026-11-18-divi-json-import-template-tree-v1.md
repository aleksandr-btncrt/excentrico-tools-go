# DIVI JSON Import: Generate the Template Values and the Page Tree Automatically

## Objective

Add an automated workflow that reads a DIVI export JSON (built in the DIVI Visual Builder and exported through Portability), works out the page structure, and produces two artifacts per edition:

1. **The values file**: `templates/<year>.json`, in the current `TemplateData` schema (`internal/services/template_data.go:13-70`). It holds the header, menu, contenido, texto, ndc and footer colours and IDs, all taken from the export.
2. **The tree file**: `templates/<year>.layout.json`. It describes the section → row → column → module hierarchy, with film-specific data marked as *slots* (title, subhead, credits, synopsis, directors, gallery and so on).

The film pipeline then renders pages from the tree file instead of the hardcoded structure in `CreateStandardFilmTemplate` (`internal/services/divi_template.go:233-287`) and the 8 embedded `.tmpl` files (`internal/services/templates/`). Designers can then restructure a festival edition in DIVI with no Go changes.

### Current state (from codebase analysis)

| Concern | Where it lives today | Problem |
|---|---|---|
| Section order | Go composer chain, `internal/services/divi_template.go:264-286` | Fixed at compile time |
| Rows/columns/modules | `.tmpl` files, e.g. `internal/services/templates/main_content.tmpl:2-22`, `internal/services/templates/footer.tmpl:2-33` | Structure is opaque text; nesting is done by injecting HTML strings (`internal/services/template_components.go:206-222`) |
| Style constants | Go constants `internal/services/divi_template.go:12-64` exposed via `DiviConsts` (`internal/services/template_components.go:31-85`) | Colours, fonts and builder versions need a recompile to change |
| Per-year values | `templates/2026.json`, loaded strictly (`internal/services/template_data.go:102-113`) | Written by hand |
| DIVI JSON reading | None. Only a writer exists (`internal/services/template_file.go:25-89`) | Nothing to build on; new code is needed |
| Tree model | None. No Section/Row/Column/Module types | Needs a new AST |

## Assumptions (ambiguous requirements resolved)

- **A1. Input format.** The input is a DIVI Portability export of a *reference film page* (a real film page the designer styled in DIVI). The importer will support these envelopes:
  - `context: "et_builder"`: `data` is `{postID: "<shortcodes>"}`. This is the same shape the tool already writes (`internal/services/template_file.go:44-48`).
  - `context: "et_builder_layouts"` (Divi Library export): `data` is `{id: {post_content, post_title, ...}}`.
  - Theme Builder exports (`et_theme_builder`) are out of scope for v1. They should be rejected with a clear error.
- **A2. Roles.** Each part of the page gets a role (header, menu, contenido, footer, plus sub-roles ficha/sinopsis/ndc/director/gallery). Roles are detected **heuristically**. An **explicit override** is also possible: the designer sets an `admin_label` in DIVI such as `xc:header`, `xc:director`, `xc:gallery`. An explicit label always wins over a heuristic.
- **A3. Unknown content is kept.** Any section, row or module without a role is kept in the tree as static content and rendered unchanged. This is what makes the tree truly data-driven.
- **A4. Rollout.** The existing hardcoded renderer stays the default and the fallback. The tree-based renderer is used only when `templates/<year>.layout.json` exists, or when a new `-layout` flag points to one. This keeps the current golden tests (`internal/services/divi_golden_test.go:86-96`) valid during the transition.
- **A5. Equivalence.** Output from the tree renderer is compared **structurally** (AST equality after whitespace normalisation), not byte-for-byte. Whitespace between shortcodes has no meaning in DIVI.
- **A6. Attribute order.** Attribute order is kept exactly as it appears in the export, so the output is deterministic and easy to diff.

## Implementation Plan

### Phase 1: Shortcode AST and parser (foundation)

- [ ] **Task 1. Define the tree model** in a new package `internal/divi` (kept separate from `services` so it stays pure and testable). Types:
  - `Node`: tag name, *ordered* attribute list, children, inner text content, and an optional `Role` and `Slot` binding.
  - Helpers to find nodes, walk the tree and read attributes.

  *Rationale:* the project has no tree representation today. Everything downstream (detection, extraction, rendering, diffing) needs one shared model.

- [ ] **Task 2. Implement a tolerant shortcode parser.** It turns a DIVI shortcode string into a `[]Node` forest. It must handle:
  - quoted attributes containing `]`, `"` entities and `@ET-DC@...@` dynamic-content tokens (see `internal/services/templates/footer.tmpl:5`);
  - raw HTML text inside modules (`et_pb_text`);
  - nested modules (`et_pb_social_media_follow_network` inside `et_pb_social_media_follow`);
  - modules with no closing tag;
  - stray characters between tags (e.g. the `\` at `internal/services/templates/footer.tmpl:9`), which become text nodes or are dropped with a warning.

  *Rationale:* the shortcode string is the real DIVI tree. A correct parser is what makes everything else work.

- [ ] **Task 3. Implement a serializer** (AST → shortcode string) that keeps attribute order and escaping. Add round-trip tests: parse(serialize(parse(x))) must equal parse(x). Use the existing golden outputs `internal/services/testdata/golden_2026.txt` and `golden_2026_other_credits.txt` as fixtures.

  *Rationale:* the renderer will emit through this serializer, and the round-trip tests prove the parser loses nothing.

### Phase 2: DIVI export reader

- [ ] **Task 4. Add an export envelope decoder** in `internal/divi`. It reads the JSON, checks `context`, and pulls out the shortcode payload(s) for the `et_builder` and `et_builder_layouts` shapes from A1.
  - If there are several entries in `data`, select one by key, or fail and list the available keys.
  - Also capture `presets` and `global_colors` from the export. These can later replace the hardcoded preset and global colours in `internal/services/template_file.go:49-71`.

  *Rationale:* this reuses the envelope shape the tool already writes. Supporting the Library export too covers the most common way designers share layouts.

### Phase 3: Role detection (analysing the content)

- [ ] **Task 5. Implement section-level role detection** with explicit rules. Check `admin_label` (`xc:<role>`) first; otherwise apply these heuristics:
  - `header`: a `fullwidth="on"` section containing `et_pb_fullwidth_header`.
  - `menu`: a `fullwidth="on"` section containing `et_pb_fullwidth_menu`.
  - `contenido`: a regular section containing `et_pb_text` modules whose text includes `FICHA TÉCNICA` / `SINOPSIS`.
  - `footer`: a section with a `global_module` attribute, or one containing `et_pb_social_media_follow` / `et_pb_search`.

  *Rationale:* these are the same four blocks the composer builds today (`internal/services/divi_template.go:265-286`), so the generated tree maps one-to-one onto the current behaviour.

- [ ] **Task 6. Implement module-level slot detection** inside the recognised sections:
  - header `title`/`subhead` attributes and `background_image` → film slots;
  - FICHA TÉCNICA text body → `credits` slot;
  - SINOPSIS body → `synopsis` slot;
  - the NdC text module → `content_notes` slot, rendered only when there is content (as `internal/services/templates/content_notes.tmpl:1-7` does today);
  - a row with an `et_pb_image` column and an `et_pb_text` column → `director` row, **repeated once per director** (copying `internal/services/templates/director.tmpl:1-2`);
  - `et_pb_gallery` `gallery_ids` → `gallery_ids` slot;
  - `et_pb_fullwidth_menu` `menu_id` → `menu_id` slot, so the `chooseWordPressMenu` override at `main.go:187-194` keeps working;
  - footer `et_pb_button` `button_text` → `button_text` slot.

  *Rationale:* the reference page holds one real film's data. Turning those values into slots is how a concrete page becomes a reusable template.

- [ ] **Task 7. Produce a detection report** (shown in the console and in `-dry-run`). It lists:
  - each section, row and module with its detected role/slot and how it was detected (label or heuristic);
  - unassigned nodes (kept as static content);
  - required roles that are **missing**, which is an error unless `-allow-partial` is set.

  *Rationale:* heuristics can be wrong. The operator needs to see what was inferred before trusting it in production.

### Phase 4: Generating the artifacts

- [ ] **Task 8. Extract a `TemplateData` (values file)** from the detected nodes:
  - `header.title_text_color`/`subhead_text_color` from the fullwidth header attributes;
  - `menu.*` from the fullwidth menu;
  - `contenido.*` gradient attributes from the section;
  - `texto.*` from the FICHA/SINOPSIS text modules;
  - `ndc.text.*` from the NdC module;
  - `footer.section.*` and `footer.button.*` from the footer.

  Run the result through the existing `Validate()` (`internal/services/template_data.go:74-98`) so the generated file is guaranteed to load with `LoadTemplateData`.

  *Rationale:* this automates the hand-written `templates/<year>.json`, and the current hardcoded pipeline can use it right away even before the tree renderer is adopted.

- [ ] **Task 9. Define and write the layout (tree) file schema** `templates/<year>.layout.json`. It contains:
  - a schema `version`;
  - the source export reference (file name, post ID, import date);
  - the ordered node tree, with per-node `tag`, ordered `attrs` (array of `[key, value]` pairs, per A6), `children`, `text`, plus optional `role`, `slot` bindings (attribute-level and content-level), `repeat` (e.g. `directors`) and `when` (e.g. `content_notes` not empty).

  Decode strictly, rejecting unknown fields, the same way `DecodeTemplateData` does at `internal/services/template_data.go:104-105`.

  *Rationale:* a separate, versioned JSON file is easy to review in git and edit by hand. The values file and the tree file can also change independently.

- [ ] **Task 10. Decide how style values and the tree relate.** Attributes in the tree that match a `TemplateData` field (Task 8) are stored as **references** to that field (e.g. `ref: header.title_text_color`), not as literals. Editing `templates/<year>.json` therefore still recolours the page. All other attributes stay literal.

  *Rationale:* this keeps the existing values file meaningful and avoids duplicating the same colour in two places.

### Phase 5: Tree-based renderer and pipeline integration

- [ ] **Task 11. Build a generic layout renderer** in `services`. It walks the layout tree and:
  - fills slots from `DiviFilmTemplate` (`internal/services/divi_template.go:116-129`), plus the computed subhead and button text (`internal/services/divi_template.go:235-241`);
  - resolves `ref` attributes against `TemplateData`;
  - expands `repeat` nodes per director;
  - skips `when` nodes when their condition is empty;
  - serialises with the Task 3 serializer.

  HTML escaping must match the current behaviour exactly: the title is escaped once (`internal/services/divi_template.go:266`), and synopsis, bio and names go through `esc`. Credits HTML is produced by the existing `CreditsComponent` (`internal/services/template_components.go:109-126`), which the renderer reuses as a slot provider.

  *Rationale:* one generic renderer replaces the composer and the per-section templates, while reusing the content-formatting logic that is already tested.

- [ ] **Task 12. Give the renderer the same signature as `GenerateDiviShortcodeTemplate`** (`internal/services/divi_template.go:217-221`). Add a selection step: if a layout is loaded, use the tree renderer; otherwise use `CreateStandardFilmTemplate`.
  - Thread an optional layout through `loadTemplateConfig` (`main.go:404-425`) → `app.New` → `GenerateCompleteTemplate` (`internal/wordpress/operations.go:467`).
  - Auto-discover `templates/<year>.layout.json`, and add an optional `-layout` flag.

  *Rationale:* a single switch point keeps the change easy to reverse and leaves the legacy path untouched (A4).

### Phase 6: CLI entry point for the automation

- [ ] **Task 13. Add an import command.** Add a new menu entry `import-divi|3` in the dispatch switch (`main.go:133-143`) and in `promptMenuSelection` (`main.go:240-250`), plus flags `-divi-export <path>`, `-divi-entry <key>` (optional), `-allow-partial` and `-force`. The command:
  1. reads the export;
  2. parses, detects and prints the report;
  3. writes `templates/<year>.json` and `templates/<year>.layout.json`.

  It honours `-dry-run`: print both artifacts, write nothing. It refuses to overwrite existing files without `-force`.

  *Rationale:* this follows the existing `flag`-plus-menu style (`main.go:56-73`, `main.go:125-143`), so both interactive and non-interactive use work.

- [ ] **Task 14. Extend `-check`** (`main.go:154-156`, `internal/app/app.go:256-277`) to validate the layout file when one is present. It should check that the schema decodes, required slots exist and every `ref` resolves against the values file.

  *Rationale:* problems are caught before a long film-processing run starts.

### Phase 7: Tests and fixtures

- [ ] **Task 15. Create a real DIVI export fixture.** Wrap the current golden output in an `et_builder` envelope, store it under `internal/divi/testdata/`, and add at least one hand-modified variant: an extra static section, a reordered section, and explicit `xc:` labels.

  *Rationale:* the repo has no real DIVI export sample (confirmed during analysis). Using the golden output as the "designer export" gives a known-correct starting point.

- [ ] **Task 16. Add an equivalence test.** Import the fixture → generate the values and layout files → render `goldenFilm` (`internal/services/divi_golden_test.go:28-53`) and the other-credits variant through the tree renderer → assert AST equality with `golden_2026.txt` / `golden_2026_other_credits.txt` (A5). Also assert that the generated values file equals `templates/2026.json` field by field.

  *Rationale:* this proves the new path reproduces production output before anyone switches to it.

- [ ] **Task 17. Add unit tests for the edge cases:**
  - parser edge cases (escaped quotes, `@ET-DC@` tokens, unclosed tags, stray text);
  - each role heuristic, and label precedence over heuristics;
  - missing-role errors;
  - zero, one and several directors in `repeat`;
  - empty content notes for `when`;
  - unknown static sections passed through unchanged;
  - strict layout decoding that rejects unknown keys (following `internal/services/template_data_test.go:65-73`);
  - CLI table tests for the new menu value (following `main_test.go`).

- [ ] **Task 18. Extend the pipeline test** in `internal/film/orchestration_test.go:140-185` with a layout-enabled run, checking that `divi_template.json` is still written and decodes.

### Phase 8: Documentation

- [ ] **Task 19. Update `README.md`** with three things:
  - the designer workflow: build or edit the reference page in DIVI → export through Portability → run `-menu import-divi -year <y> -divi-export <file>` → review the report → commit both files;
  - the `xc:` admin-label convention;
  - the layout schema.

  *Rationale:* the automation only helps if the people working in DIVI know the naming convention that makes detection reliable.

## Verification Criteria

- Importing the golden-based fixture produces a `templates/<year>.json` that passes `LoadTemplateData` and matches `templates/2026.json` field by field.
- The tree renderer's output for both golden films is AST-equal to `internal/services/testdata/golden_2026*.txt`.
- An export with an extra, unrecognised section produces a page that contains that section in the same position, with no Go changes.
- An export missing a required role (e.g. no header) fails with a report that names the missing role, unless `-allow-partial` is set.
- With no `*.layout.json` present, all existing tests (golden, template data, orchestration) pass unchanged, so the legacy path is untouched.
- `-dry-run` on import writes no files. Without `-force`, existing files are never overwritten.
- `-check` reports a broken `ref` or an unknown layout key before any processing.
- `go test ./...` and `go vet ./...` pass.

## Potential Risks and Mitigations

1. **Shortcode parsing is fragile** (quotes, `]` inside attributes, dynamic-content tokens, raw HTML).
   Mitigation: a dedicated parser with round-trip tests on the golden fixtures (Task 3), and lenient handling of stray text with warnings instead of hard failures.
2. **Heuristic role detection misclassifies a module** (e.g. two `et_pb_text` modules both look like FICHA).
   Mitigation: explicit `xc:` admin labels always win (A2), the detection report is reviewed before writing (Task 7), and missing or duplicate roles are errors.
3. **Film-specific values from the reference page leak into every page** (e.g. the sample film's title left as a literal).
   Mitigation: slot detection binds every known film field (Task 6), and the report flags header/text literals that look like film data.
4. **Escaping differences cause double-escaped or unescaped HTML.**
   Mitigation: reuse the existing `esc` rules and `CreditsComponent`, and pin the result with the equivalence tests (Task 16).
5. **The pipeline breaks while the new path is introduced.**
   Mitigation: the new renderer is opt-in and only used when a layout file exists (A4), and the legacy golden tests stay as they are.
6. **DIVI 5 changes the storage format** (block-based JSON instead of shortcodes).
   Mitigation: isolate parsing behind the `internal/divi` envelope and parser interfaces, and version the layout schema so a DIVI 5 reader can be added later without changing the renderer.
7. **The `menu_id` and `global_module` IDs differ between staging and production WordPress.**
   Mitigation: `menu_id` stays a slot overridden by `chooseWordPressMenu` (`main.go:187-194`), and the report highlights every WordPress post/menu ID found in the export.

## Alternative Approaches

1. **Generate `.tmpl` files instead of a JSON tree.** The importer would write Go `text/template` files with `{{.Field}}` placeholders, loaded at runtime instead of embedded. *Trade-offs:* reuses the current rendering model and needs the least new runtime code. But the tree stays opaque text, it cannot be validated structurally, and repetition and conditions need template logic in generated files.
2. **Values-only import (no tree).** Only Task 8: extract `templates/<year>.json` from the export and keep the hardcoded tree. *Trade-offs:* very small and low risk, and could ship first as an intermediate milestone. But it does not meet the goal of making the tree data-driven.
3. **Use the reference page directly as the template at runtime** (no intermediate layout file). Each run parses the DIVI export and replaces slots on the fly. *Trade-offs:* one less artifact. But detection would run on every film, with no committed, reviewable tree, so a heuristic change could silently change production output.
4. **Explicit placeholder text in DIVI** (the designer types `{{title}}`, `{{synopsis}}` directly into modules). *Trade-offs:* binding is completely clear and needs no heuristics. But designers can no longer preview a realistic page in DIVI. This could be supported alongside the labels as an extra explicit override.
