# DIVI JSON Import: Generate the Template Values and the Page Tree (v2 – sample-driven)

## What changed from v1

- **Real samples are coming.** The user is collecting a site-level DIVI template export ("website template", probably a Theme Builder or Divi Library export) and 1–2 film pages that use it. A new **Phase 0** analyses those samples before any code is written, and the formats the importer supports are decided from them rather than assumed.
- **Film data is found by comparing films.** With two or more films on the same layout, nodes and attributes that **differ** between films become slots (film data). Those that are **identical** stay static template content. The v1 pattern rules and `xc:` labels remain, but only to name the slots and to handle the case where only one film is available.
- **The site template and the film page are kept as separate layers.** The site-level export (header/footer/global sections) and the film body are treated as separate inputs. Theme Builder support moves from out-of-scope into scope if the sample turns out to be one.
- **Divi 5 is checked up front.** By late 2026 the export may use Divi 5 block markup (`<!-- wp:divi/... -->`) instead of `[et_pb_*]` shortcodes. Phase 0 decides which parser is needed.

## v3 note: Phase 0 outcome (2026-12-07)

- **Sample:** one 2027 film page export. It is stored **anonymized** (film title, people, texts, film image URLs and media IDs replaced by fictitious values; base64 images blanked) as `internal/divi/testdata/samples/film_sample_2027.json`. The original export is not committed. **No second film and no site template are available.**
- **Format:** `context: "et_builder"`, Divi 4 shortcodes (builder 4.27.7). No Divi 5 blocks, so only the shortcode parser is built. `et_builder_layouts` is also read; `et_theme_builder` is rejected with a clear error.
- **Layer split:** there is no Theme Builder layer. The film page holds all four sections (header, menu, contenido, footer), so the importer uses the v1 single-layer model and `-divi-site` is dropped.
- **Slots:** with one film, slots are found by pattern rules and `xc:` admin labels only (risk 2). The report marks every binding as `pattern` or `label`, and lists static literals that contain the sample's film data.
- **Refs:** style attributes are bound to `TemplateData` fields by role and position (the same table used to extract `templates/<year>.json`), not by matching values, because one sample repeats the same colours in many places.
- **Privacy:** the importer stores every slot-bound attribute as a `{{slot}}` placeholder, so a layout never carries the sample film's data; a test enforces it.
- **Drift vs generated output:** the 2027 page differs structurally from `golden_2026.txt` (header gradient, second footer button, telegram instead of twitter, footer colours). The layout keeps these as static content, so no Go change is needed.

## Objective

Add an import step that reads the DIVI site template export plus 1–N film page exports and produces:

1. `templates/<year>.json`: the values file, in the existing `TemplateData` schema (`internal/services/template_data.go:13-70`).
2. `templates/<year>.layout.json`: the page tree (section → row → column → module), with film data marked as slots, replacing the hardcoded structure in `internal/services/divi_template.go:233-287` and `internal/services/templates/*.tmpl`.

## Sample collection guide (for the user)

These are the files to collect and what to check in each.

| Sample | How to export | What to check |
|---|---|---|
| Site template | Divi → Theme Builder → Portability → Export (or Divi Library → Export for a saved layout) | `context` value: `et_theme_builder`, `et_builder_layouts` or `et_builder` |
| Film page 1 | Edit the film page in the Visual Builder → Portability (top-right icon) → Export | `context: "et_builder"`, `data` key = post ID |
| Film page 2 | Same, for a **different** film using the same layout | Ideally: different director count, one with content notes (NdC) and one without |

Notes:
- **Divi 5 check:** open the JSON and check whether the content contains `[et_pb_section` (Divi 4 shortcodes) or `wp:divi/section` (Divi 5 blocks).
- **File size:** exports can embed base64 images in `images`. For fixtures, those `encoded` values can be blanked; the structure is what matters.
- **Location:** put the raw files in `internal/divi/testdata/samples/` (or `docs/samples/divi/` if they should not be test fixtures). Name them `site_template.json`, `film_<slug>.json`.
- **IDs:** note the menu ID and the footer `global_module` ID in the samples. They should match `templates/2026.json:8` (`163`) and `templates/2026.json:36` (`12678`) if the samples come from the 2026 site.

## Assumptions

- **A1.** The input formats are confirmed in Phase 0. The importer must support at least `et_builder` (film pages), and `et_theme_builder` / `et_builder_layouts` if the site template sample uses them.
- **A2.** Slots are found by comparing films first, then named by pattern rules or `xc:` admin labels. With only one film, pattern rules alone are used, and the report shows that the result is less certain.
- **A3.** Unknown or unrecognised nodes are kept as static content.
- **A4.** The current hardcoded renderer stays as the fallback. The tree renderer is used only when a layout file exists.
- **A5.** Output is compared structurally (AST equality after whitespace normalisation), not byte-for-byte.
- **A6.** Attribute order from the export is kept.

## Implementation Plan

### Phase 0: Sample analysis (no production code)

- [x] Task 0.1. Collect the samples per the guide above and store them in the repo. *Rationale:* every later decision depends on the real format.
- [x] Task 0.2. Identify the envelope types (`context`) and the markup generation (Divi 4 shortcodes vs Divi 5 blocks). Record the outcome in the plan as a v3 note. *Rationale:* this decides whether Phase 1 builds a shortcode parser, a block parser, or both.
- [x] Task 0.3. Compare the film samples with the current golden output (`internal/services/testdata/golden_2026.txt`). List which sections are in the site template (Theme Builder header/footer) and which are in the film body, and where the live pages differ from what the program generates today. *Rationale:* if the header/menu/footer now live in the Theme Builder, the film page tree may only need the contenido part, which changes the scope a lot.
- [x] Task 0.4. Decide on the final split between the site layer and the film layer, and on the required roles. Update the Verification Criteria accordingly.

### Phase 1: Tree model and parser

- [x] Task 1. Define the `internal/divi` tree model: a node with tag, ordered attributes, children, text, and an optional role/slot binding.
- [x] Task 2. Implement the parser for the markup confirmed in Task 0.2. For shortcodes it must handle quoted `]`, `@ET-DC@…@` tokens (`internal/services/templates/footer.tmpl:5`), raw HTML in `et_pb_text`, nested modules and stray text (`internal/services/templates/footer.tmpl:9`).
- [x] Task 3. Implement the serializer, with round-trip tests on the real samples **and** the golden files.

### Phase 2: Export readers

- [x] Task 4. Implement envelope decoders for the confirmed contexts:
  - `et_builder`: `data` = `{postID: content}`.
  - `et_builder_layouts`: `data` = `{id: {post_content, …}}`.
  - `et_theme_builder` (if confirmed): template entries reference header/body/footer layouts, each holding its own content.

  Also capture `presets` and `global_colors`, which can replace the hardcoded ones in `internal/services/template_file.go:49-71`.

### Phase 3: Finding slots by comparing films

- [ ] *(deferred: needs a second film sample; single-film fallback via pattern rules and `xc:` labels is used)* Task 5. **Align the film trees.** Match nodes across the 1–N film pages by position and tag. Handle repeated rows (e.g. a different number of director rows) by grouping consecutive rows with the same shape into one `repeat` group. Handle sections or modules that appear in only some films (e.g. NdC) as `when` conditions.
- [ ] *(deferred: needs a second film sample; single-film fallback via pattern rules and `xc:` labels is used)* Task 6. **Classify by comparison.** Attributes and text that are the same in all films → static. Those that differ → candidate slots.
- [x] Task 7. **Name the slots** by matching candidate values against known film fields: title, subhead (`country · year · duration`, `internal/services/divi_template.go:235`), synopsis, credits, director name/bio/image, `gallery_ids`, background image, and button text. `xc:` admin labels override. Values that differ but can't be named are reported as **unresolved slots**, so they are never silently frozen as static values.
- [x] Task 8. **Assign section roles** (header, menu, contenido, footer, or the reduced set decided in Task 0.4) with the v1 pattern rules, overridable by labels.
- [x] Task 9. **Produce a detection report:** the roles, the slots with how each was found (comparison, pattern rule or label), static nodes, unresolved slots, and missing required roles.

### Phase 4: Generating the files

- [x] Task 10. Extract `TemplateData` from the static style attributes of the recognised roles, and validate it with `Validate()` (`internal/services/template_data.go:74-98`).
- [x] Task 11. Write the versioned, strictly decoded `templates/<year>.layout.json`. It contains ordered nodes, `slot`/`ref`/`repeat`/`when` bindings, and the source sample references. Style attributes that match a `TemplateData` field are written as `ref` (pointers to that field).

### Phase 5: Renderer and pipeline

- [x] Task 12. Build the generic layout renderer:
  - fill slots from `DiviFilmTemplate` (`internal/services/divi_template.go:116-129`);
  - resolve `ref` attributes against `TemplateData`;
  - expand `repeat` per director;
  - skip `when` nodes when their condition is empty;
  - reuse `CreditsComponent` (`internal/services/template_components.go:109-126`) and the current escaping rules.
- [x] Task 13. Switch on the layout in `GenerateDiviShortcodeTemplate` (`internal/services/divi_template.go:217-221`). Pass the layout through `loadTemplateConfig` (`main.go:404-425`) → `app.New` → `internal/wordpress/operations.go:467`. Auto-discover `templates/<year>.layout.json`, and add an optional `-layout` flag.

### Phase 6: CLI

- [x] Task 14. Add an `import-divi|3` menu option (`main.go:133-143`, `main.go:240-250`) with these flags:
  - ~~`-divi-site <path>` (optional site template)~~ dropped in v3 (no site layer);
  - `-divi-film <path>` (one page for now; repeatable once comparison lands), plus `-divi-entry`;
  - `-allow-partial`;
  - `-force`;
  - support for `-dry-run`.
- [x] Task 15. Extend `-check` (`internal/app/app.go:256-277`) to validate the layout file and its `ref`s.

### Phase 7: Tests

- [x] Task 16. Add equivalence tests on the real samples: rendering each sample film's data through the generated layout must give a page AST-equal to that film's exported page (a "leave-one-out" check across films).
- [x] Task 17. Add a backward-compatibility test: build a fixture from the golden output in an `et_builder` envelope, import it, render `goldenFilm` (`internal/services/divi_golden_test.go:28-53`), and check AST equality with `golden_2026*.txt`.
- [x] Task 18. Add unit tests for:
  - parser edge cases;
  - comparing films with different director counts and with/without NdC;
  - unresolved-slot reporting;
  - label precedence;
  - strict layout decoding;
  - CLI menu parsing (`main_test.go` style);
  - a layout-enabled pipeline run in `internal/film/orchestration_test.go:140-185`.

### Phase 8: Docs

- [x] Task 19. Add a README section: the export steps (from the sample guide), the import command, the `xc:` label convention, and the layout schema.

## Verification Criteria

- Phase 0 produces a written decision on the formats (context and Divi 4 vs 5) and on the site/film layer split, before Phase 1 starts.
- For every sample film, re-rendering its own data through the generated layout gives a page AST-equal to its export.
- The generated `templates/<year>.json` passes `LoadTemplateData`. For the 2026 samples it matches `templates/2026.json`, or the differences are listed in the report.
- Values that differ between films are never written as static. They are either named slots or listed as unresolved.
- With no layout file present, all existing tests pass unchanged.
- `-dry-run` writes nothing, and nothing is overwritten without `-force`.

## Potential Risks and Mitigations

1. **The samples are Divi 5 block markup.**
   Mitigation: Phase 0 detects this. The parser sits behind the `internal/divi` interface, so the block parser replaces the shortcode parser and the later phases are unaffected.
2. **Only one film sample is available, so comparison can't be used.**
   Mitigation: fall back to pattern rules and labels, show the lower certainty in the report, and recommend a second film with a different director count.
3. **Two samples happen to share a value that is really film data** (e.g. same country or year).
   Mitigation: naming by known film fields (Task 7) still binds them, and the report flags pattern-only bindings.
4. **The live pages have drifted from the generated output** (manual edits in WordPress).
   Mitigation: Task 0.3 makes that drift visible up front. The user decides whether the samples or the current golden output is the reference.
5. **Large base64 images bloat the fixtures.**
   Mitigation: blank the `encoded` fields when storing fixtures.
6. **Theme Builder sections overlap with the per-page header/menu/footer**, so they would be duplicated on the page.
   Mitigation: the layer split decided in Task 0.4, with the importer refusing to emit a role in the film layer when the site layer already provides it.

## Alternative Approaches

1. **Values-only import first.** Ship Tasks 0–4 and 10 as a milestone that only automates `templates/<year>.json`, then add the tree. This gives the quickest value at the lowest risk.
2. **Pattern rules only, no comparison.** Simpler, but less reliable with real, hand-edited pages.
3. **Placeholders typed in DIVI** (`{{title}}`). Fully explicit, but designers lose realistic previews. It could be supported as an extra override.
4. **Generate `.tmpl` files instead of a JSON tree.** Reuses the current rendering, but the structure stays opaque text and can't be checked.
