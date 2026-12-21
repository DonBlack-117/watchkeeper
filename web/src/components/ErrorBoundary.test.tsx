import { render, screen } from "@testing-library/react";
import { ErrorBoundary } from "./ErrorBoundary";

function Broken(): never {
  throw new Error("bad data");
}

describe("ErrorBoundary", () => {
  it("shows a reload button instead of a blank page when a view crashes", () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    render(
      <ErrorBoundary>
        <Broken />
      </ErrorBoundary>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent(/went wrong/i);
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
  });
});
