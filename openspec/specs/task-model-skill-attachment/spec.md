# task-model-skill-attachment Specification

## Purpose
Define how task commands attach Open WebUI Skills to the configured task models.

## Requirements
### Requirement: Task command attaches skills to the configured task model
The CLI SHALL provide `oictl tasks skills attach [--external] <skill-id>...` to attach existing skills by exact skill ID to the configured Open WebUI task model.

#### Scenario: Skills are attached to the default task model
- **WHEN** the user runs `oictl tasks skills attach review-helper ops-helper`
- **THEN** the CLI fetches task config, resolves `TASK_MODEL` to a model, validates each skill ID directly via `GET /api/v1/skills/id/<skill-id>`, and posts an updated model payload whose `meta.skillIds` includes those skill IDs

#### Scenario: Skills are attached to the external task model
- **WHEN** the user runs `oictl tasks skills attach --external review-helper`
- **THEN** the CLI resolves `TASK_MODEL_EXTERNAL` from task config and attaches that skill ID to that model's `meta.skillIds`

### Requirement: Skill attachment is idempotent
The CLI SHALL preserve existing model metadata and SHALL NOT duplicate skill IDs already present in `meta.skillIds`.

#### Scenario: Skill is already attached
- **WHEN** the resolved task model already has `meta.skillIds` containing the requested skill ID
- **THEN** the CLI leaves that ID present once and does not add a duplicate entry

#### Scenario: New skills are appended
- **WHEN** the resolved task model has existing `meta.skillIds` and the user attaches additional skills
- **THEN** the CLI preserves existing skill ID order and appends newly attached IDs in argument order

### Requirement: Task skill attachment validates resources before mutation
The CLI SHALL reject missing task model config, unresolved task models, unknown skill IDs, and malformed existing `meta.skillIds` before submitting a model update.

#### Scenario: Task model config is missing
- **WHEN** the selected task config field is empty
- **THEN** the CLI exits non-zero with a clear error and does not submit a model update

#### Scenario: Skill ID is not found
- **WHEN** a skill argument does not match an existing skill by exact ID
- **THEN** the CLI exits non-zero with a not-found error and does not submit a model update

#### Scenario: Existing skill IDs are malformed
- **WHEN** the resolved model has `meta.skillIds` that is not an array of strings
- **THEN** the CLI exits non-zero with a validation error and does not submit a model update
