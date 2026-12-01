interface PlaceholderPageProps {
  title: string;
  endpointHint: string;
  description: string;
}

export function PlaceholderPage({ title, endpointHint, description }: PlaceholderPageProps) {
  return (
    <section
      style={{
        backgroundColor: "#ffffff",
        border: "1px solid #e2e8f0",
        borderRadius: "10px",
        padding: "24px",
      }}
    >
      <h1 style={{ margin: "0 0 8px", fontSize: "20px" }}>{title}</h1>
      <p style={{ margin: "0 0 12px", color: "#475569", fontSize: "14px" }}>{description}</p>
      <code
        style={{
          display: "inline-block",
          padding: "4px 8px",
          borderRadius: "6px",
          backgroundColor: "#f1f5f9",
          color: "#0f172a",
          fontSize: "12px",
        }}
      >
        {endpointHint}
      </code>
    </section>
  );
}
