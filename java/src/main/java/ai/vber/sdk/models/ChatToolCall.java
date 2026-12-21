package ai.vber.sdk.models;

/** A function call requested by the model; send its id back in the tool message. */
public final class ChatToolCall extends ApiObject {
    private String id;
    private String type;
    private Function function;

    public String id() { return id; }
    public String type() { return type; }
    public Function function() { return function; }

    /** Name and JSON-encoded arguments. */
    public static final class Function extends ApiObject {
        private String name;
        private String arguments;

        public String name() { return name; }
        public String arguments() { return arguments; }
    }
}
