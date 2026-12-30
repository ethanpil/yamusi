/** Something to ask. A Conflict from the API fits as it is. */
export interface Question {
  title: string;
  body: string;
  options: { id: string; label: string }[];
}

interface Pending {
  question: Question;
  answer: (choice: string | null) => void;
}

/** Asks one question at a time, in the dialog that App shows. */
export class Questions {
  #queue = $state.raw<Pending[]>([]);

  get current(): Question | null {
    return this.#queue[0]?.question ?? null;
  }

  /**
   * Returns the ID of the chosen option, or null if the person cancels. The same question again, such
   * as after a double tap, takes the place of the first, so that nobody has to answer it twice.
   */
  ask = (question: Question): Promise<string | null> => {
    const old = this.#queue.find((pending) => same(pending.question, question));
    old?.answer(null);
    return new Promise((answer) => {
      const pending = { question, answer };
      this.#queue = old
        ? this.#queue.map((other) => (other === old ? pending : other))
        : [...this.#queue, pending];
    });
  };

  answer(choice: string | null): void {
    const [first, ...rest] = this.#queue;
    this.#queue = rest;
    first?.answer(choice);
  }
}

function same(a: Question, b: Question): boolean {
  return a.title === b.title && a.body === b.body;
}

export const questions = new Questions();
