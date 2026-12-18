// @ts-check

/**
 * Romy Core OpenAPI v1 contracts used by Romy-Face.
 * Mirrors api/openapi.yaml; ready for progressive migration to .ts files.
 */

/**
 * @typedef {object} CoreHealthResponse
 * @property {boolean} ok
 * @property {string} service
 * @property {number} api_version
 * @property {string} time
 * @property {{ version: string, commit?: string, built_at?: string, modified: boolean }} [build]
 */

/**
 * @typedef {object} ConnectorInstanceSummary
 * @property {string} id
 * @property {string} type_id
 * @property {string} name
 * @property {boolean} enabled
 * @property {string} [base_url]
 * @property {"managed"|"external"} ownership
 * @property {"unknown"|"reachable"|"unreachable"} connectivity
 * @property {"unknown"|"ready"|"loading"|"not_reported"|"unavailable"} [readiness]
 * @property {string} [version]
 * @property {string} [checked_at]
 */

/**
 * @typedef {object} ConnectorCapability
 * @property {string} operation_id
 * @property {"supported"|"unsupported"|"conditional"} declared
 * @property {"unknown"|"detected"|"verified"|"unavailable"} observed
 * @property {string} [checked_at]
 * @property {string} [evidence]
 * @property {string} [detail]
 */

/**
 * @typedef {object} ConnectorCapabilitiesResponse
 * @property {boolean} ok
 * @property {string} connector_id
 * @property {string} [detail]
 * @property {ConnectorCapability[]} capabilities
 */

/**
 * @typedef {object} ConnectorHealthObservation
 * @property {string} instance_id
 * @property {string} type_id
 * @property {"unknown"|"reachable"|"unreachable"} connectivity
 * @property {"unknown"|"ready"|"loading"|"not_reported"|"unavailable"} [readiness]
 * @property {string} [version]
 * @property {string} [checked_at]
 * @property {string} [evidence]
 * @property {string} [detail]
 */

/**
 * @typedef {object} ConnectorOperation
 * @property {string} id
 * @property {"native"|"translated"|"conditional"|"unsupported"} support
 * @property {string} modality
 * @property {string} [description]
 * @property {string[]} [limitations]
 */

/**
 * @typedef {object} ConnectorTypeProfile
 * @property {string} id
 * @property {string} name
 * @property {string} category
 * @property {string} definition_version
 * @property {string} [description]
 * @property {string[]} [protocols]
 * @property {string[]} [modalities]
 * @property {ConnectorOperation[]} [operations]
 * @property {string[]} [limitations]
 */

/**
 * @typedef {object} ModelInstallationRef
 * @property {string} provider
 * @property {string} backend_id
 * @property {string} model_id
 */

/**
 * @typedef {object} ModelArtifactEntry
 * @property {string} [provider]
 * @property {string[]} providers
 * @property {string} [digest]
 * @property {string} format
 * @property {number} size_bytes
 * @property {string} [parameter_size]
 * @property {string} [quantization]
 * @property {ModelInstallationRef[]} installations
 */

/**
 * @typedef {object} ModelCatalogueEntry
 * @property {string} id
 * @property {string} name
 * @property {string[]} [aliases]
 * @property {string} [family]
 * @property {string} discovered_at
 * @property {ModelArtifactEntry[]} artifacts
 */

/**
 * @typedef {object} ModelCatalogueError
 * @property {string} backend_id
 * @property {string} provider
 * @property {string} error
 */

/**
 * @typedef {object} ModelCatalogueSnapshot
 * @property {string} generated_at
 * @property {ModelCatalogueEntry[]} entries
 * @property {ModelCatalogueError[]} errors
 */

/**
 * @typedef {object} ChatMessage
 * @property {"system"|"user"|"assistant"} role
 * @property {string} content
 */

/**
 * @typedef {object} InferenceUsage
 * @property {number} [prompt_tokens]
 * @property {number} [completion_tokens]
 * @property {number} [total_tokens]
 */

/**
 * @typedef {object} ChatResponse
 * @property {ChatMessage} message
 * @property {boolean} done
 * @property {string} [finish_reason]
 * @property {InferenceUsage} [usage]
 */

/**
 * @typedef {object} GenerateResponse
 * @property {string} text
 * @property {boolean} done
 * @property {string} [finish_reason]
 * @property {InferenceUsage} [usage]
 */

/**
 * @typedef {object} TaskRouteStep
 * @property {string} capability_id
 * @property {string} backend_id
 * @property {string} model
 */

/**
 * @typedef {object} TaskRoutePlan
 * @property {string} task
 * @property {string} [intent]
 * @property {string} [summary]
 * @property {TaskRouteStep[]} steps
 * @property {boolean} feasible
 * @property {boolean} ready_to_execute
 * @property {boolean} requires_approval
 * @property {string[]} [missing_integrations]
 * @property {string} [clarification]
 * @property {number} confidence
 * @property {string[]} [validation_errors]
 * @property {string[]} [warnings]
 * @property {string} dispatcher_backend_id
 * @property {string} dispatcher_model
 * @property {string} planned_at
 */

export {};
