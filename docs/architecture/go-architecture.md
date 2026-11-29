# Go Architecture

`architecture/model.yaml` is the architecture model of
[ADR-065](../adrs/adr-065-go-implementation-and-engineering-standards.md). It
gives the layers, the components, the packages of each component, and the
components and modules that each component can use. The
[#1583 design](issue-1583-architecture-model-design.md) gives the schema and the
rules.

`archcheck check` checks the repository against the model. The diagram shows
the layers, the components, and the uses that the model permits. A dashed arrow
shows a use that the model permits only for test files.
`archcheck diagram -write` makes the diagram from the model, and CI fails when
the diagram differs from the model. Do not edit the diagram by hand.

<!-- Generated from architecture/model.yaml by archcheck diagram. Do not edit. -->
```mermaid
flowchart TB
    subgraph layer_application[application]
        component_ssh_startup[ssh-startup]
    end
    subgraph layer_adapters[adapters]
        component_ssh_client[ssh-client]
    end
    subgraph layer_core[core]
        component_configuration[configuration]
        component_project_state[project-state]
        component_project_environment[project-environment]
        component_soc_ca[soc-ca]
        component_ssh_material[ssh-material]
        component_secret_redaction[secret-redaction]
    end
    subgraph layer_foundation[foundation]
        component_canonical_forms[canonical-forms]
        component_digest[digest]
        component_clock[clock]
        component_deadline_wait[deadline-wait]
        component_host_http[host-http]
        component_certificate_verification[certificate-verification]
        component_secure_file[secure-file]
        component_file_lock[file-lock]
    end
    subgraph layer_tools[tools]
        component_regressioncheck_command[regressioncheck-command]
        component_mutationcheck_command[mutationcheck-command]
        component_archcheck_command[archcheck-command]
        component_regression_check[regression-check]
        component_mutation_check[mutation-check]
        component_architecture_check[architecture-check]
        component_check_command[check-command]
        component_go_layout[go-layout]
        component_git[git]
        component_git_test_support[git-test-support]
        component_gate_fixtures[gate-fixtures]
        component_conformance_suite[conformance-suite]
    end
    subgraph layer_build[build]
        component_caddy_build[caddy-build]
    end
    component_regressioncheck_command --> component_regression_check
    component_regressioncheck_command --> component_check_command
    component_regressioncheck_command -. test .-> component_git_test_support
    component_mutationcheck_command --> component_mutation_check
    component_mutationcheck_command --> component_check_command
    component_mutationcheck_command -. test .-> component_git_test_support
    component_archcheck_command --> component_architecture_check
    component_archcheck_command --> component_check_command
    component_archcheck_command -. test .-> component_git_test_support
    component_regression_check --> component_git
    component_regression_check --> component_go_layout
    component_regression_check -. test .-> component_git_test_support
    component_mutation_check --> component_git
    component_mutation_check --> component_go_layout
    component_mutation_check -. test .-> component_git_test_support
    component_architecture_check --> component_git
    component_architecture_check --> component_go_layout
    component_architecture_check -. test .-> component_git_test_support
    component_git -. test .-> component_git_test_support
    component_git_test_support -. test .-> component_git
    component_file_lock --> component_deadline_wait
    component_configuration --> component_canonical_forms
    component_configuration --> component_secure_file
    component_project_state --> component_configuration
    component_project_state --> component_secure_file
    component_project_state --> component_file_lock
    component_project_environment --> component_configuration
    component_project_environment --> component_secure_file
    component_soc_ca --> component_certificate_verification
    component_soc_ca --> component_digest
    component_soc_ca --> component_secure_file
    component_ssh_material --> component_project_state
    component_ssh_material --> component_secure_file
    component_ssh_material --> component_file_lock
    component_secret_redaction --> component_canonical_forms
    component_ssh_client --> component_ssh_material
    component_ssh_startup --> component_ssh_material
```
<!-- End of the generated diagram. -->
