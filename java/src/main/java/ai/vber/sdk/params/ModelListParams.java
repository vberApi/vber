package ai.vber.sdk.params;

/** Filters of GET /v1/models. */
public final class ModelListParams extends Params<ModelListParams> {
    public ModelListParams modality(String value) {
        return put("modality", value);
    }

    public ModelListParams taskType(String value) {
        return put("task_type", value);
    }

    /** en or zh-TW. */
    public ModelListParams locale(String value) {
        return put("locale", value);
    }
}
