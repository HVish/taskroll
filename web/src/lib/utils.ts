export { cn } from "cn"

// counted is a number of things in words: "1 task", "2 tasks".
export const counted = (n: number, thing: string) => `${n} ${thing}${n === 1 ? "" : "s"}`;
