package ai.vber.sdk.models;

/** The error stored on a failed task (same vocabulary as ApiException). */
public final class TaskError extends ApiObject {
    private String type;
    private String code;
    private String message;
    private String param;

    public String type() { return type; }
    public String code() { return code; }
    public String message() { return message; }
    public String param() { return param; }
}
