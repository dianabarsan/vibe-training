import { useFormStatus } from "react-dom";

type SubmitButtonProps = {
  label: string;
  busyLabel: string;
};

/** A form's submit button that shows it's busy while the form's action runs. */
export function SubmitButton({ label, busyLabel }: SubmitButtonProps) {
  const { pending } = useFormStatus();
  return (
    <button type="submit" disabled={pending}>
      {pending ? busyLabel : label}
    </button>
  );
}
