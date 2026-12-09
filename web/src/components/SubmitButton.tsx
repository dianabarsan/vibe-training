import { useFormStatus } from "react-dom";

type SubmitButtonProps = {
  label: string;
  busyLabel: string;
  /** Disabled for a reason other than the form's action running. */
  isDisabled?: boolean;
};

/** A form's submit button that shows it's busy while the form's action runs. */
export function SubmitButton({
  label,
  busyLabel,
  isDisabled = false,
}: SubmitButtonProps) {
  const { pending } = useFormStatus();
  return (
    <button type="submit" disabled={pending || isDisabled}>
      {pending ? busyLabel : label}
    </button>
  );
}
