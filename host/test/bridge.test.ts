import { describe, expect, test } from "bun:test"
import { rowOf, whereOf } from "../src/bridge"

describe("the data bridge", () => {
  test("a filter becomes rookery.data's Where", () => {
    expect(whereOf({ state: "open" })).toEqual({
      variant: "field",
      value: { field: "state", condition: { eq: { variant: "text", value: "open" } } },
    })
    expect(whereOf({ n: { gte: 1, lt: 8 }, or: [{ a: null }, { not: { b: { in: [1, 2] } } }] })).toEqual({
      variant: "and",
      value: [
        {
          variant: "field",
          value: {
            field: "n",
            condition: { gte: { variant: "int", value: 1 }, lt: { variant: "int", value: 8 } },
          },
        },
        {
          variant: "or",
          value: [
            {
              variant: "field",
              value: { field: "a", condition: { eq: { variant: "null", value: null } } },
            },
            {
              variant: "not",
              value: {
                variant: "field",
                value: {
                  field: "b",
                  condition: {
                    in: [
                      { variant: "int", value: 1 },
                      { variant: "int", value: 2 },
                    ],
                  },
                },
              },
            },
          ],
        },
      ],
    })
    expect(whereOf({})).toEqual({ variant: "and", value: [] })
    expect(() => whereOf({ a: [1] })).toThrow()
    expect(() => whereOf({ a: { like: "x" } })).toThrow()
  })

  test("a row becomes the SDK's flat row", () => {
    const at = new Date("2026-11-29T10:00:00Z")
    expect(
      rowOf({
        id: "0193",
        rev: 2n,
        user: "u1",
        createdAt: at,
        createdBy: "user:ada",
        values: { text: { variant: "text", value: "milk" } },
      }),
    ).toEqual({
      text: "milk",
      id: "0193",
      rev: 2,
      userId: "u1",
      createdAt: at.toISOString(),
      createdBy: "user:ada",
      updatedAt: at.toISOString(),
      updatedBy: null,
    })
  })
})
